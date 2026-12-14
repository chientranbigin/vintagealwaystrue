package handlers

import (
	"fmt"
	"log"
	"sync"
	"time"

	"sale-app/models"
	"sale-app/services"
)

// Orphan sweep settings.
const (
	orphanSweepPrefix     = "sale/"            // only product images; Cloudinary samples / root assets are left alone
	orphanMinAge          = 7 * 24 * time.Hour // just-uploaded images may not be linked to a product yet
	orphanMaxDeletePerRun = 1000
	orphanMinKeepIDs      = 1000 // abort if the DB returned suspiciously few references
	orphanMaxRatio        = 0.30 // abort if more than 30% of all assets look orphaned
)

// Images referenced from code rather than the DB (Facebook post end card).
var orphanSweepPinnedURLs = []string{
	"https://res.cloudinary.com/leq5n17r/image/upload/v1794836672/sale/1794836670476969000_ummmmmmm.jpg",
}

// OrphanSweepResult reports one run of sweepOrphanCloudinaryAssets.
type OrphanSweepResult struct {
	DryRun         bool      `json:"dry_run"`
	StartedAt      time.Time `json:"started_at"`
	FinishedAt     time.Time `json:"finished_at,omitempty"`
	Running        bool      `json:"running"`
	TotalAssets    int       `json:"total_assets"`
	KeptReferenced int       `json:"kept_referenced"`
	KeptRecent     int       `json:"kept_recent"`
	Orphans        int       `json:"orphans"`
	OrphanMB       float64   `json:"orphan_mb"`
	Deleted        int       `json:"deleted"`
	Remaining      int       `json:"remaining_orphans"` // left for the next run (per-run cap)
	Sample         []string  `json:"sample,omitempty"`
	Error          string    `json:"error,omitempty"`
}

var (
	orphanSweepMu   sync.Mutex
	orphanSweepLast *OrphanSweepResult
)

// sweepOrphanCloudinaryAssets lists every image under orphanSweepPrefix on Cloudinary and deletes
// the ones that no product / product image row references (the keep list), except images newer
// than orphanMinAge. Sold products past retention lose their DB references in
// cleanupSoldProductImages, so their files are picked up here as orphans too.
func (h *SaleV2Handler) sweepOrphanCloudinaryAssets(dryRun bool) *OrphanSweepResult {
	res := &OrphanSweepResult{DryRun: dryRun, StartedAt: time.Now()}
	defer func() { res.FinishedAt = time.Now() }()
	if h.Storage == nil {
		res.Error = "cloudinary is not configured"
		return res
	}

	// 1. Keep list: every public ID the DB still points at, plus pinned images.
	var paths []string
	if err := h.DB.Raw(`SELECT path_thumb FROM products WHERE path_thumb IS NOT NULL AND path_thumb != ''
		UNION ALL SELECT image_thumb_scale FROM products WHERE image_thumb_scale IS NOT NULL AND image_thumb_scale != ''
		UNION ALL SELECT file_path FROM product_images WHERE file_path IS NOT NULL AND file_path != ''`).Scan(&paths).Error; err != nil {
		res.Error = "keep list query failed: " + err.Error()
		return res
	}
	paths = append(paths, orphanSweepPinnedURLs...)
	keep := make(map[string]bool, len(paths))
	for _, p := range paths {
		if id := services.ExtractPublicID(p); id != "" {
			keep[id] = true
		}
	}
	if len(keep) < orphanMinKeepIDs {
		res.Error = fmt.Sprintf("aborted: keep list has only %d ids", len(keep))
		return res
	}

	// 2. Everything on Cloudinary under the prefix.
	assets, err := h.Storage.ListCloudinaryAssets(orphanSweepPrefix)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.TotalAssets = len(assets)

	var orphanIDs []string
	var orphanBytes int64
	for _, a := range assets {
		switch {
		case keep[a.PublicID]:
			res.KeptReferenced++
		case time.Since(a.CreatedAt) < orphanMinAge:
			res.KeptRecent++
		default:
			orphanIDs = append(orphanIDs, a.PublicID)
			orphanBytes += a.Bytes
		}
	}
	res.Orphans = len(orphanIDs)
	res.OrphanMB = float64(orphanBytes) / (1024 * 1024)
	for i := 0; i < len(orphanIDs) && i < 10; i++ {
		res.Sample = append(res.Sample, orphanIDs[i])
	}
	if res.TotalAssets > 0 && float64(res.Orphans)/float64(res.TotalAssets) > orphanMaxRatio {
		res.Error = fmt.Sprintf("aborted: %d of %d assets look orphaned (> %.0f%%)", res.Orphans, res.TotalAssets, orphanMaxRatio*100)
		return res
	}
	if dryRun || len(orphanIDs) == 0 {
		res.Remaining = len(orphanIDs)
		return res
	}

	// 3. Delete (capped per run).
	batch := orphanIDs
	if len(batch) > orphanMaxDeletePerRun {
		batch = batch[:orphanMaxDeletePerRun]
	}
	deleted, err := h.Storage.DeleteFromCloudinary(batch)
	res.Deleted = deleted
	res.Remaining = len(orphanIDs) - len(batch)
	if err != nil {
		res.Error = err.Error()
	}
	log.Printf("[cloudinary-orphans] total=%d orphans=%d (%.1f MB) deleted=%d remaining=%d err=%v",
		res.TotalAssets, res.Orphans, res.OrphanMB, deleted, res.Remaining, err)
	return res
}

// startOrphanSweep runs the sweep in the background (cron callers time out quickly) unless one is
// already running, and returns the latest known result.
func (h *SaleV2Handler) startOrphanSweep(dryRun bool) *OrphanSweepResult {
	orphanSweepMu.Lock()
	if orphanSweepLast != nil && orphanSweepLast.Running {
		last := *orphanSweepLast
		orphanSweepMu.Unlock()
		return &last
	}
	running := &OrphanSweepResult{DryRun: dryRun, StartedAt: time.Now(), Running: true}
	prev := orphanSweepLast
	orphanSweepLast = running
	orphanSweepMu.Unlock()

	go func() {
		res := h.sweepOrphanCloudinaryAssets(dryRun)
		orphanSweepMu.Lock()
		orphanSweepLast = res
		orphanSweepMu.Unlock()
	}()
	if prev != nil {
		return prev
	}
	return running
}

// CloudinaryCleanupResult reports one run of cleanupSoldProductImages.
type CloudinaryCleanupResult struct {
	DryRun             bool   `json:"dry_run"`
	EligibleProducts   int64  `json:"eligible_products_total"` // all SOLD products past retention that still have images
	ProcessedProducts  int    `json:"processed_products"`      // handled in this run (capped by limit)
	AssetsToDelete     int    `json:"assets_to_delete"`
	SkippedShared      int    `json:"skipped_shared_assets"` // still referenced by a product we keep
	DeletedOnCloud     int    `json:"deleted_on_cloudinary"`
	ClearedDetailRows  int64  `json:"cleared_detail_rows"`
	ClearedProductRows int64  `json:"cleared_product_rows"`
	Error              string `json:"error,omitempty"`
}

// cleanupSoldProductImages deletes the Cloudinary images (main, scaled and detail) of SOLD
// products whose last order (or last update, when there is no order) is older than 60 days,
// excluding any product that still belongs to an open (non-COMPLETED, non-CANCEL) order
// such as ON HOLD, NEW, READY FOR SHIPPING, or A SHIP NOW, then clears those image
// references in the DB. At most `limit` products are handled per run so the nightly cron
// works through the backlog gradually. With dryRun it only reports what would be deleted.
func (h *SaleV2Handler) cleanupSoldProductImages(dryRun bool, limit int) CloudinaryCleanupResult {
	res := CloudinaryCleanupResult{DryRun: dryRun}
	if limit <= 0 {
		limit = 500
	}
	if limit > 2000 {
		limit = 2000
	}

	const eligibleSQL = `
		FROM products p
		LEFT JOIN order_products op ON op.product_id = p.id
		LEFT JOIN orders o ON o.id = op.order_id
		WHERE p.status = 'SOLD'
		  AND ((p.path_thumb IS NOT NULL AND p.path_thumb != '')
		    OR (p.image_thumb_scale IS NOT NULL AND p.image_thumb_scale != '')
		    OR EXISTS (SELECT 1 FROM product_images pi WHERE pi.product_id = p.id))
		  AND NOT EXISTS (
		    SELECT 1
		    FROM order_products op2
		    JOIN orders o2 ON o2.id = op2.order_id
		    WHERE op2.product_id = p.id
		      AND COALESCE(o2.status, '') NOT IN ('COMPLETED', 'CANCEL')
		  )
		GROUP BY p.id, p.updated_at
		HAVING COALESCE(MAX(o.created_at), p.updated_at) < NOW() - INTERVAL 60 DAY`

	if err := h.DB.Raw(`SELECT COUNT(*) FROM (SELECT p.id ` + eligibleSQL + `) x`).Scan(&res.EligibleProducts).Error; err != nil {
		res.Error = err.Error()
		return res
	}
	var ids []uint
	if err := h.DB.Raw(`SELECT p.id `+eligibleSQL+` ORDER BY COALESCE(MAX(o.created_at), p.updated_at) ASC LIMIT ?`, limit).
		Scan(&ids).Error; err != nil {
		res.Error = err.Error()
		return res
	}
	res.ProcessedProducts = len(ids)
	if len(ids) == 0 {
		return res
	}

	// Collect the Cloudinary public IDs of the selected products.
	var products []models.Product
	h.DB.Select("id", "path_thumb", "image_thumb_scale").Where("id IN ?", ids).Find(&products)
	var details []models.ProductImage
	h.DB.Where("product_id IN ?", ids).Find(&details)

	candidates := map[string]bool{}
	add := func(p *string) {
		if p != nil {
			if pid := services.ExtractPublicID(*p); pid != "" {
				candidates[pid] = true
			}
		}
	}
	for i := range products {
		add(products[i].PathThumb)
		add(products[i].ImageThumbScale)
	}
	for i := range details {
		add(&details[i].FilePath)
	}

	// Never delete an asset that another (kept) product still points at.
	var keptPaths []string
	h.DB.Raw(`SELECT path_thumb FROM products WHERE id NOT IN ? AND path_thumb IS NOT NULL AND path_thumb != ''
		UNION ALL SELECT image_thumb_scale FROM products WHERE id NOT IN ? AND image_thumb_scale IS NOT NULL AND image_thumb_scale != ''
		UNION ALL SELECT file_path FROM product_images WHERE product_id NOT IN ? AND file_path != ''`, ids, ids, ids).Scan(&keptPaths)
	for _, kp := range keptPaths {
		if pid := services.ExtractPublicID(kp); pid != "" && candidates[pid] {
			delete(candidates, pid)
			res.SkippedShared++
		}
	}

	publicIDs := make([]string, 0, len(candidates))
	for pid := range candidates {
		publicIDs = append(publicIDs, pid)
	}
	res.AssetsToDelete = len(publicIDs)
	if dryRun {
		return res
	}

	if h.Storage == nil || h.Storage.CloudName == "" {
		res.Error = "cloudinary is not configured"
		return res
	}
	deleted, err := h.Storage.DeleteFromCloudinary(publicIDs)
	res.DeletedOnCloud = deleted
	if err != nil {
		// Leave the DB untouched so the next run retries these products.
		res.Error = err.Error()
		log.Printf("[cloudinary-cleanup] delete failed after %d assets: %v", deleted, err)
		return res
	}

	r := h.DB.Where("product_id IN ?", ids).Delete(&models.ProductImage{})
	res.ClearedDetailRows = r.RowsAffected
	r = h.DB.Model(&models.Product{}).Where("id IN ?", ids).
		Updates(map[string]interface{}{"path_thumb": nil, "image_thumb_scale": nil})
	res.ClearedProductRows = r.RowsAffected
	log.Printf("[cloudinary-cleanup] products=%d assets=%d deleted=%d shared_skipped=%d remaining=%d",
		len(ids), len(publicIDs), deleted, res.SkippedShared, res.EligibleProducts-int64(len(ids)))
	return res
}
