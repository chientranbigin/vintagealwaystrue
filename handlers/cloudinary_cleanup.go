package handlers

import (
	"log"

	"sale-app/models"
	"sale-app/services"
)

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
// then clears those image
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
