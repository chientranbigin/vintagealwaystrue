package handlers

import (
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"sale-app/config"
	"sale-app/models"
	"sale-app/services"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type SmartUploadJob struct {
	SessionID        string
	OriginalFileName string
	MainImagePath    string
	DetailPaths      []string
	ProductType      string
}

type SaleV2Handler struct {
	DB          *gorm.DB
	Cfg         *config.Config
	Storage     *services.StorageService
	Vision      *services.VisionService
	FB          *services.FacebookService
	AIContent   *services.AIContentService
	UploadQueue chan SmartUploadJob
}

func NewSaleV2Handler(db *gorm.DB, cfg *config.Config) *SaleV2Handler {
	fbPageID := ""
	fbPageToken := ""
	mediaBase := ""
	fbMainPageID := ""
	fbMainPageToken := ""
	if cfg != nil {
		fbPageID = cfg.FBPageID
		fbPageToken = cfg.FBPageToken
		mediaBase = cfg.MediaBaseURL
		fbMainPageID = cfg.FBMainPageID
		fbMainPageToken = cfg.FBMainPageToken
	}
	h := &SaleV2Handler{
		DB:          db,
		Cfg:         cfg,
		Storage:     services.NewStorageService(),
		Vision:      services.NewVisionService(),
		FB:          services.NewFacebookService(db, fbPageID, fbPageToken, mediaBase, fbMainPageID, fbMainPageToken),
		AIContent:   services.NewAIContentService(),
		UploadQueue: make(chan SmartUploadJob, 100),
	}
	// Run 1 background worker to serialize heavy image processing and prevent OOM
	h.StartWorkers(1)
	return h
}

func (h *SaleV2Handler) StartWorkers(count int) {
	for i := 0; i < count; i++ {
		go func(workerID int) {
			for job := range h.UploadQueue {
				h.processSmartUploadJob(job)
			}
		}(i + 1)
	}
}

func (h *SaleV2Handler) FormatImagePath(path string) string {
	if path == "" {
		return ""
	}
	if strings.Contains(path, "tadimedia.vn") {
		path = strings.Replace(path, "www.tadimedia.vn", "vintagealwaystrue.id.vn", 1)
		path = strings.Replace(path, "tadimedia.vn", "vintagealwaystrue.id.vn", 1)
	}
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return services.DeliveryURL(path)
	}
	clean := strings.TrimLeft(path, "/")
	if strings.HasPrefix(clean, "storage/") {
		clean = strings.TrimPrefix(clean, "storage/")
	}
	if clean == "" {
		return ""
	}
	return services.DeliveryURL(h.Cfg.MediaBaseURL + clean)
}

func (h *SaleV2Handler) formatProduct(p *models.Product) {
	if p.PathThumb != nil && *p.PathThumb != "" {
		formatted := h.FormatImagePath(*p.PathThumb)
		p.PathThumb = &formatted
	}
	if p.ImageThumbScale != nil && *p.ImageThumbScale != "" {
		formatted := h.FormatImagePath(*p.ImageThumbScale)
		p.ImageThumbScale = &formatted
		p.ImageThumbScaleURL = &formatted
	}
	if (p.ImageThumbScaleURL == nil || *p.ImageThumbScaleURL == "") && p.PathThumb != nil && *p.PathThumb != "" {
		// No scaled thumbnail yet: serve a small Cloudinary transform instead of the original.
		small := services.GridThumbURL(*p.PathThumb)
		p.ImageThumbScaleURL = &small
	}
	if p.ImageThumbScaleURL != nil && *p.ImageThumbScaleURL != "" {
		p.DisplayThumbURL = p.ImageThumbScaleURL
	} else if p.PathThumb != nil && *p.PathThumb != "" {
		p.DisplayThumbURL = p.PathThumb
	}
	for i := range p.Images {
		p.Images[i].FilePath = h.FormatImagePath(p.Images[i].FilePath)
	}
	p.SizeFormatted = formatProductSizes(p)
}

// LaravelPagination matches Laravel's JSON pagination structure
type LaravelPagination struct {
	CurrentPage int         `json:"current_page"`
	Data        interface{} `json:"data"`
	From        int         `json:"from"`
	LastPage    int         `json:"last_page"`
	PerPage     int         `json:"per_page"`
	To          int         `json:"to"`
	Total       int64       `json:"total"`
}

func (h *SaleV2Handler) Products(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "60"))
	if limit < 1 {
		limit = 60
	}
	if limit > 2000 {
		limit = 2000
	}
	offset := (page - 1) * limit

	subQuery := "(SELECT product_id, DATE_FORMAT(MAX(created_at), '%Y-%m-%d %H:%i:%s') as latest_upload FROM product_upload_logs WHERE product_id IS NOT NULL GROUP BY product_id) as upload_summary"

	query := h.DB.Model(&models.Product{}).
		Joins("LEFT JOIN " + subQuery + " ON upload_summary.product_id = products.id").
		Preload("Images").
		Preload("Sizes")

	// Search filter
	if search := c.Query("search"); search != "" {
		names := strings.Split(search, ",")
		var conds []string
		var args []interface{}
		for _, n := range names {
			n = strings.TrimSpace(n)
			if n != "" {
				conds = append(conds, "products.name LIKE ?")
				args = append(args, "%"+n+"%")
			}
		}
		if len(conds) > 0 {
			query = query.Where(strings.Join(conds, " OR "), args...)
		}
	}

	// Status filter
	if status := c.Query("status"); status != "" {
		query = query.Where("products.status = ?", status)
	}

	// Filter out empty thumbnails for standard Product Vault grid (limit <= 60) unless include_empty_thumb is true
	if limit <= 60 && c.Query("include_empty_thumb") != "true" {
		query = query.Where("products.path_thumb IS NOT NULL AND products.path_thumb != ''")
	}

	// Type filter
	if pType := c.Query("type"); pType != "" {
		query = query.Where("products.type = ?", pType)
	}

	// Size filters (EXISTS subquery handles ranges and avoid duplicates/join collision)
	applySizeFilter := func(key, fromVal, toVal string) {
		key = strings.TrimSpace(key)
		fromVal = strings.TrimSpace(fromVal)
		toVal = strings.TrimSpace(toVal)
		if key == "" {
			return
		}
		subQuery := "SELECT 1 FROM sizes WHERE sizes.product_id = products.id AND sizes.name = ?"
		args := []interface{}{key}
		if fromVal != "" {
			if fVal, err := strconv.ParseFloat(fromVal, 64); err == nil {
				subQuery += " AND sizes.value >= ?"
				args = append(args, fVal)
			}
		}
		if toVal != "" {
			if tVal, err := strconv.ParseFloat(toVal, 64); err == nil {
				subQuery += " AND sizes.value <= ?"
				args = append(args, tVal)
			}
		}
		query = query.Where("EXISTS ("+subQuery+")", args...)
	}

	applySizeFilter(c.Query("from_search_key"), c.Query("from_search_value"), c.Query("to_search_value"))
	applySizeFilter(c.Query("from_search_key_2"), c.Query("from_search_value_2"), c.Query("to_search_value_2"))
	applySizeFilter(c.Query("from_search_key_3"), c.Query("from_search_value_3"), c.Query("to_search_value_3"))

	var total int64
	query.Count(&total)

	// Sorting
	if c.Query("sort") == "upload" {
		query = query.Order("COALESCE(upload_summary.latest_upload, products.created_at) DESC")
	} else if c.Query("sort") == "v1" {
		query = query.Order("products.status ASC, products.id DESC")
	} else {
		query = query.Order("products.id DESC")
	}

	var products []models.Product
	query.Select("products.*, upload_summary.latest_upload").Limit(limit).Offset(offset).Find(&products)

	for i := range products {
		h.formatProduct(&products[i])
	}

	lastPage := int(math.Ceil(float64(total) / float64(limit)))
	if lastPage == 0 {
		lastPage = 1
	}

	c.JSON(http.StatusOK, LaravelPagination{
		CurrentPage: page,
		Data:        products,
		From:        offset + 1,
		LastPage:    lastPage,
		PerPage:     limit,
		To:          offset + len(products),
		Total:       total,
	})
}

func (h *SaleV2Handler) ProductDetail(c *gin.Context) {
	id := c.Param("id")
	var product models.Product
	if err := h.DB.Preload("Images").Preload("Sizes").First(&product, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Product not found"})
		return
	}

	h.formatProduct(&product)

	// Fetch latest upload time from logs
	var latestUpload *time.Time
	h.DB.Model(&models.ProductUploadLog{}).
		Where("product_id = ?", product.ID).
		Select("MAX(created_at)").
		Scan(&latestUpload)
	if latestUpload != nil {
		formatted := latestUpload.Format("2006-01-02 15:04:05")
		product.LatestUpload = &formatted
	}

	c.JSON(http.StatusOK, product)
}

func (h *SaleV2Handler) Orders(c *gin.Context) {
	status := c.Query("status")
	isNewTab := status == "NEW"

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	limitStr := c.Query("limit")
	limit := 10
	if limitStr != "" {
		limit, _ = strconv.Atoi(limitStr)
	}

	// For NEW tab, show all orders without pagination limit
	noLimit := isNewTab || (limitStr != "" && limit <= 0)

	query := h.DB.Model(&models.Order{})

	if status != "" {
		if status == "NEW" {
			query = query.Where("orders.status != ? AND orders.status != ?", "COMPLETED", "READY FOR SHIPPING").Order("orders.status ASC")
		} else {
			query = query.Where("orders.status = ?", status)
		}
	}

	if search := c.Query("search"); search != "" {
		sUpper := "%" + strings.ToUpper(search) + "%"
		query = query.Joins("LEFT JOIN order_products ON order_products.order_id = orders.id").
			Joins("LEFT JOIN products ON products.id = order_products.product_id").
			Where("UPPER(orders.name) LIKE ? OR orders.phone LIKE ? OR UPPER(orders.address) LIKE ? OR UPPER(products.name) LIKE ?", sUpper, "%"+search+"%", sUpper, sUpper)
	}

	var total int64
	query.Distinct("orders.id").Count(&total)

	var orders []models.Order
	dbQuery := query.Distinct().Select("orders.*").Preload("Products.Images").Preload("Products.Sizes").Order("orders.id DESC")
	offset := 0
	if !noLimit {
		offset = (page - 1) * limit
		dbQuery = dbQuery.Limit(limit).Offset(offset)
	}
	dbQuery.Find(&orders)

	now := time.Now()
	for i := range orders {
		o := &orders[i]
		if o.CreatedAt != nil {
			o.IsOld = now.Sub(*o.CreatedAt).Hours() >= 72 // 3 days
			o.CreatedAtHuman = FormatTimeAgo(o.CreatedAt)
		}

		if o.IsPaid {
			o.ViettelAmount = 0
		} else {
			tot := int64(0)
			dep := int64(0)
			if o.TotalAmount != nil {
				tot = *o.TotalAmount
			}
			if o.DepositAmount != nil {
				dep = *o.DepositAmount
			}
			o.ViettelAmount = tot - dep
		}

		var uniqueProducts []models.Product
		seen := make(map[uint]bool)
		for _, p := range o.Products {
			if !seen[p.ID] {
				seen[p.ID] = true
				uniqueProducts = append(uniqueProducts, p)
			}
		}
		o.Products = uniqueProducts

		for j := range o.Products {
			h.formatProduct(&o.Products[j])
		}
	}

	perPage := limit
	lastPage := 1
	if noLimit {
		perPage = int(total)
		if perPage == 0 {
			perPage = 1
		}
	} else if limit > 0 {
		lastPage = int(math.Ceil(float64(total) / float64(limit)))
		if lastPage == 0 {
			lastPage = 1
		}
	}

	c.JSON(http.StatusOK, LaravelPagination{
		CurrentPage: page,
		Data:        orders,
		From:        offset + 1,
		LastPage:    lastPage,
		PerPage:     perPage,
		To:          offset + len(orders),
		Total:       total,
	})
}

// OrderStats returns statistics for Yesterday, Today, and Current Month (parity with V1)
func (h *SaleV2Handler) OrderStats(c *gin.Context) {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil || loc == nil {
		loc = time.FixedZone("UTC+7", 7*3600)
	}
	now := time.Now().In(loc)
	todayStr := now.Format("2006-01-02")
	yesterdayStr := now.AddDate(0, 0, -1).Format("2006-01-02")

	type StatResult struct {
		Count int64   `json:"count"`
		Total float64 `json:"revenue"`
	}

	soldByDay := func(dateStr string) StatResult {
		var res StatResult
		h.DB.Table("order_products").
			Select("COUNT(products.id) as count, COALESCE(SUM(products.price), 0) as total").
			Joins("JOIN orders ON orders.id = order_products.order_id").
			Joins("JOIN products ON products.id = order_products.product_id").
			Where("DATE(COALESCE(order_products.created_at, orders.created_at)) = ?", dateStr).
			Scan(&res)

		var adj float64
		h.DB.Table("orders").
			Select("COALESCE(SUM(COALESCE(additional_amount, 0) - COALESCE(freeship_amount, 0) - CASE WHEN is_freeship THEN COALESCE(shipping_fee, 0) ELSE 0 END), 0)").
			Where("DATE(orders.created_at) = ? AND EXISTS (SELECT 1 FROM order_products WHERE order_products.order_id = orders.id)", dateStr).
			Scan(&adj)

		res.Total += adj
		if res.Total < 0 {
			res.Total = 0
		}
		return res
	}

	todayStat := soldByDay(todayStr)
	yesterdayStat := soldByDay(yesterdayStr)

	startOfMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	endOfMonth := startOfMonth.AddDate(0, 1, 0).Add(-time.Second)

	var currentTotalOrder int64
	var currentTotalFinalPrice float64
	h.DB.Table("orders").
		Where("created_at BETWEEN ? AND ?", startOfMonth, endOfMonth).
		Count(&currentTotalOrder)
	h.DB.Table("orders").
		Where("created_at BETWEEN ? AND ?", startOfMonth, endOfMonth).
		Select("COALESCE(SUM(COALESCE(final_amount, total_amount, 0)), 0)").
		Scan(&currentTotalFinalPrice)

	c.JSON(http.StatusOK, gin.H{
		"yesterday": gin.H{
			"count":   yesterdayStat.Count,
			"revenue": int64(yesterdayStat.Total),
		},
		"today": gin.H{
			"count":   todayStat.Count,
			"revenue": int64(todayStat.Total),
		},
		"current_month": gin.H{
			"count":   currentTotalOrder,
			"revenue": int64(currentTotalFinalPrice),
		},
	})
}

func (h *SaleV2Handler) OrderDetail(c *gin.Context) {
	id := c.Param("id")
	var order models.Order
	if err := h.DB.Preload("Products.Images").Preload("Products.Sizes").First(&order, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}

	var uniqueProducts []models.Product
	seen := make(map[uint]bool)
	for _, p := range order.Products {
		if !seen[p.ID] {
			seen[p.ID] = true
			uniqueProducts = append(uniqueProducts, p)
		}
	}
	order.Products = uniqueProducts

	for j := range order.Products {
		h.formatProduct(&order.Products[j])
	}

	if order.CreatedAt != nil {
		order.CreatedAtHuman = FormatTimeAgo(order.CreatedAt)
	}

	c.JSON(http.StatusOK, order)
}

func (h *SaleV2Handler) StoreOrder(c *gin.Context) {
	var req struct {
		Name             string                   `json:"name"`
		Phone            string                   `json:"phone"`
		Address          string                   `json:"address"`
		Note             string                   `json:"note"`
		Desc             string                   `json:"desc"`
		TotalAmount      int64                    `json:"total_amount"`
		FinalAmount      *int64                   `json:"final_amount"`
		DepositAmount    int64                    `json:"deposit_amount"`
		AdditionalAmount int64                    `json:"additional_amount"`
		FreeshipAmount   float64                  `json:"freeship_amount"`
		ShippingFee      *float64                 `json:"shipping_fee"`
		IsFreeship       bool                     `json:"is_freeship"`
		IsPaid           bool                     `json:"is_paid"`
		Status           string                   `json:"status"`
		Products         []uint                   `json:"products"`
		ProductsInfo     []map[string]interface{} `json:"products_info"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	shippingFee := float64(0)
	if req.IsFreeship {
		if req.ShippingFee != nil {
			shippingFee = *req.ShippingFee
		} else {
			shippingFee = 15000
		}
	}

	finalAmount := req.TotalAmount - int64(shippingFee)
	if req.FinalAmount != nil && (!req.IsFreeship || *req.FinalAmount == req.TotalAmount-int64(shippingFee)) {
		finalAmount = *req.FinalAmount
	}
	if finalAmount < 0 {
		finalAmount = 0
	}

	order := models.Order{
		Name:             &req.Name,
		Phone:            &req.Phone,
		Address:          &req.Address,
		Note:             &req.Note,
		Desc:             &req.Desc,
		TotalAmount:      &req.TotalAmount,
		FinalAmount:      &finalAmount,
		DepositAmount:    &req.DepositAmount,
		AdditionalAmount: &req.AdditionalAmount,
		FreeshipAmount:   &req.FreeshipAmount,
		ShippingFee:      &shippingFee,
		IsFreeship:       req.IsFreeship,
		IsPaid:           req.IsPaid,
		Status:           &req.Status,
	}

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		// Auto create/link Consumer
		cleanedPhone := strings.ReplaceAll(req.Phone, " ", "")
		if cleanedPhone != "" {
			var cons models.Consumer
			if err := tx.Where("phone = ?", cleanedPhone).First(&cons).Error; err != nil {
				cons = models.Consumer{
					Name:    &req.Name,
					Phone:   &cleanedPhone,
					Address: &req.Address,
				}
				if err := tx.Create(&cons).Error; err == nil {
					cID := int(cons.ID)
					order.ConsumerID = &cID
				}
			} else {
				cID := int(cons.ID)
				order.ConsumerID = &cID
				updates := map[string]interface{}{}
				if (cons.Address == nil || *cons.Address == "") && req.Address != "" {
					updates["address"] = req.Address
				}
				if (cons.Name == nil || *cons.Name == "") && req.Name != "" {
					updates["name"] = req.Name
				}
				if len(updates) > 0 {
					tx.Model(&cons).Updates(updates)
				}
			}
		}

		// Price updates if any (apply before computing fallback totals)
		for _, info := range req.ProductsInfo {
			if idVal, ok := info["id"]; ok {
				if priceVal, ok2 := info["price"]; ok2 {
					idFloat, _ := idVal.(float64)
					priceFloat, _ := priceVal.(float64)
					tx.Model(&models.Product{}).Where("id = ?", uint(idFloat)).Update("price", int64(priceFloat))
				}
			}
		}

		var cleanProducts []uint
		seenP := make(map[uint]bool)
		for _, pID := range req.Products {
			if pID > 0 && !seenP[pID] {
				seenP[pID] = true
				cleanProducts = append(cleanProducts, pID)
			}
		}

		// If total_amount was not provided (0) and products are selected, compute from product prices
		if (order.TotalAmount == nil || *order.TotalAmount == 0) && len(cleanProducts) > 0 {
			var itemsTotal int64
			tx.Table("products").Where("id IN ?", cleanProducts).Select("COALESCE(SUM(price), 0)").Scan(&itemsTotal)
			calcTotal := itemsTotal + req.AdditionalAmount - int64(req.FreeshipAmount)
			if calcTotal < 0 {
				calcTotal = 0
			}
			order.TotalAmount = &calcTotal
			calcFinal := calcTotal - int64(shippingFee)
			if calcFinal < 0 {
				calcFinal = 0
			}
			order.FinalAmount = &calcFinal
		}

		if err := tx.Create(&order).Error; err != nil {
			return err
		}

		for _, pID := range cleanProducts {
			op := models.OrderProduct{OrderID: &order.ID, ProductID: &pID}
			if err := tx.Create(&op).Error; err != nil {
				return err
			}
		}

		// Update product status to SOLD
		soldStatus := "SOLD"
		if len(cleanProducts) > 0 {
			if err := tx.Model(&models.Product{}).Where("id IN ?", cleanProducts).Update("status", soldStatus).Error; err != nil {
				return err
			}
		}

		return nil
	})

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.updateProductStatuses()

	if h.FB != nil {
		for _, pID := range req.Products {
			if pID > 0 {
				h.FB.Dispatch(pID, services.FBActionSold)
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "order": order})
}

func (h *SaleV2Handler) SmartOrderCreate(c *gin.Context) {
	var text string

	var req struct {
		Description string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err == nil && req.Description != "" {
		text = req.Description
	} else {
		text = c.PostForm("description")
	}

	text = strings.TrimSpace(text)
	if text == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Nội dung đơn hàng (description) không được để trống"})
		return
	}

	smartService := services.NewSmartOrderService()
	parsed, err := smartService.ParseDescription(c.Request.Context(), text)
	if err != nil {
		parsed = smartService.FallbackParse(text)
	}

	// Find matched AVAILABLE products by code/name
	var matchedProducts []models.Product
	var cleanProductIDs []uint
	var unmatchedCodes []string
	seenProductIDs := make(map[uint]bool)

	for _, code := range parsed.Products {
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		var prod models.Product
		if err := h.DB.Where("LOWER(name) LIKE ? AND status = 'AVAILABLE'", "%"+strings.ToLower(code)+"%").
			Preload("Images").Preload("Sizes").
			Order("id DESC").
			First(&prod).Error; err == nil {
			if !seenProductIDs[prod.ID] {
				seenProductIDs[prod.ID] = true
				h.formatProduct(&prod)
				matchedProducts = append(matchedProducts, prod)
				cleanProductIDs = append(cleanProductIDs, prod.ID)
			}
		} else {
			unmatchedCodes = append(unmatchedCodes, code)
		}
	}

	var itemsTotal int64
	for _, p := range matchedProducts {
		itemsTotal += int64Val(p.Price)
	}

	// Consumer handling & Order creation in transaction
	cleanPhone := strings.ReplaceAll(parsed.Phone, " ", "")
	var order models.Order
	status := "NEW"

	txErr := h.DB.Transaction(func(tx *gorm.DB) error {
		var consumerID *int
		if cleanPhone != "" {
			var cons models.Consumer
			if err := tx.Where("phone = ?", cleanPhone).First(&cons).Error; err != nil {
				cons = models.Consumer{
					Name:    strPtr(parsed.Name),
					Phone:   strPtr(cleanPhone),
					Address: strPtr(parsed.Address),
				}
				if err := tx.Create(&cons).Error; err == nil {
					cID := int(cons.ID)
					consumerID = &cID
				}
			} else {
				cID := int(cons.ID)
				consumerID = &cID
				updates := map[string]interface{}{}
				if (cons.Name == nil || *cons.Name == "") && parsed.Name != "" {
					updates["name"] = parsed.Name
				}
				if (cons.Address == nil || *cons.Address == "") && parsed.Address != "" {
					updates["address"] = parsed.Address
				}
				if len(updates) > 0 {
					tx.Model(&cons).Updates(updates)
				}
			}
		}

		order = models.Order{
			ConsumerID:  consumerID,
			Name:        strPtr(parsed.Name),
			Phone:       strPtr(cleanPhone),
			Address:     strPtr(parsed.Address),
			Note:        strPtr(parsed.Note),
			Desc:        nil,
			Status:      strPtr(status),
			TotalAmount: int64Ptr(itemsTotal),
			FinalAmount: int64Ptr(itemsTotal),
		}

		if err := tx.Create(&order).Error; err != nil {
			return err
		}

		for _, pID := range cleanProductIDs {
			prodID := pID
			oID := order.ID
			op := models.OrderProduct{
				OrderID:   &oID,
				ProductID: &prodID,
			}
			if err := tx.Create(&op).Error; err != nil {
				return err
			}
		}

		if len(cleanProductIDs) > 0 {
			if err := tx.Model(&models.Product{}).Where("id IN ?", cleanProductIDs).Update("status", "SOLD").Error; err != nil {
				return err
			}
		}

		return nil
	})

	if txErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": txErr.Error()})
		return
	}

	h.updateProductStatuses()

	if h.FB != nil {
		for _, pID := range cleanProductIDs {
			h.FB.Dispatch(pID, services.FBActionSold)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success":          true,
		"order":            order,
		"order_id":         order.ID,
		"matched_products": matchedProducts,
		"unmatched_codes":  unmatchedCodes,
		"parsed":           parsed,
		"message":          "Đơn hàng thông minh đã được tạo thành công!",
	})
}

func (h *SaleV2Handler) SmartOrderParse(c *gin.Context) {
	var text string
	var req struct {
		Description string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err == nil && req.Description != "" {
		text = req.Description
	} else {
		text = c.PostForm("description")
	}

	text = strings.TrimSpace(text)
	if text == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Nội dung phân tích không được để trống"})
		return
	}

	smartService := services.NewSmartOrderService()
	parsed, err := smartService.ParseDescription(c.Request.Context(), text)
	if err != nil {
		parsed = smartService.FallbackParse(text)
	}

	var matchedProducts []models.Product
	var unmatchedCodes []string
	seenProductIDs := make(map[uint]bool)

	for _, code := range parsed.Products {
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		var prod models.Product
		if err := h.DB.Where("LOWER(name) LIKE ? AND status = 'AVAILABLE'", "%"+strings.ToLower(code)+"%").
			Preload("Images").Preload("Sizes").
			Order("id DESC").
			First(&prod).Error; err == nil {
			if !seenProductIDs[prod.ID] {
				seenProductIDs[prod.ID] = true
				h.formatProduct(&prod)
				matchedProducts = append(matchedProducts, prod)
			}
		} else {
			unmatchedCodes = append(unmatchedCodes, code)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success":          true,
		"parsed":           parsed,
		"matched_products": matchedProducts,
		"unmatched_codes":  unmatchedCodes,
	})
}

func (h *SaleV2Handler) CustomerHistory(c *gin.Context) {
	phone := c.Param("phone")
	var orders []models.Order
	h.DB.Where("phone = ?", phone).Preload("Products.Images").Order("id DESC").Find(&orders)
	for i := range orders {
		for j := range orders[i].Products {
			h.formatProduct(&orders[i].Products[j])
		}
	}
	c.JSON(http.StatusOK, orders)
}

func (h *SaleV2Handler) Consumers(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset := (page - 1) * limit

	var total int64
	h.DB.Model(&models.Consumer{}).Count(&total)

	var consumers []models.Consumer
	h.DB.Order("id DESC").Limit(limit).Offset(offset).Find(&consumers)

	c.JSON(http.StatusOK, LaravelPagination{
		CurrentPage: page,
		Data:        consumers,
		From:        offset + 1,
		LastPage:    int(math.Ceil(float64(total) / float64(limit))),
		To:          offset + len(consumers),
		Total:       total,
	})
}

func normalizeProductSizes(pType string, sizes []models.Size) []models.Size {
	if pType != "TROUSERS" && pType != "SHORT" {
		return sizes
	}

	hasBottom := false
	hasTop := false
	for _, s := range sizes {
		if s.Name == nil || s.Value == nil {
			continue
		}
		if *s.Name == "EO QUẦN" || *s.Name == "ĐÁY" || *s.Name == "DÀI QUẦN" {
			hasBottom = true
		}
		if *s.Name == "VAI" || *s.Name == "NGỰC" || *s.Name == "DÀI ÁO" {
			hasTop = true
		}
	}

	// Only remap if top sizes exist and bottom sizes DO NOT exist (defensive fallback for old cached clients)
	if hasTop && !hasBottom {
		nameMap := map[string]string{
			"VAI":        "EO QUẦN",
			"NGỰC":       "ĐÁY",
			"EO":         "ĐÙI",
			"DÀI ÁO":     "DÀI QUẦN",
			"DÀI ÁO SAU": "ỐNG",
			"DÀI TAY":    "DƯ LAI",
		}
		for i := range sizes {
			if sizes[i].Name != nil {
				if newName, ok := nameMap[*sizes[i].Name]; ok {
					nameCopy := newName
					sizes[i].Name = &nameCopy
				}
			}
		}
	}
	return sizes
}

func (h *SaleV2Handler) StoreProduct(c *gin.Context) {
	var req struct {
		Type        string `json:"type" form:"type" binding:"required"`
		Price       int64  `json:"price" form:"price"`
		Description string `json:"description" form:"description"`
		Sizes       []struct {
			Name  string   `json:"name"`
			Value *float64 `json:"value"`
		} `json:"sizes"`
	}

	if err := c.ShouldBind(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	prefixMap := map[string]string{
		"TROUSERS":          "TS",
		"HARRINGTON_JACKET": "HJ",
		"JACKET":            "JK",
		"SHIRT":             "ST",
		"BLAZER":            "BZ",
		"TIE":               "TI",
		"BELT":              "BE",
		"GILE":              "GL",
		"POLO SHIRT":        "PS",
		"HAT":               "HA",
		"SUIT":              "SU",
	}

	prefix := req.Type
	if p, ok := prefixMap[req.Type]; ok {
		prefix = p
	}

	var latest models.Product
	h.DB.Where("type = ?", req.Type).Order("id DESC").First(&latest)
	re := regexp.MustCompile(`\d+`)
	num := 1
	if latest.Name != nil {
		if m := re.FindString(*latest.Name); m != "" {
			if n, err := strconv.Atoi(m); err == nil {
				num = n + 1
			}
		}
	}
	codeName := fmt.Sprintf("%s%d", prefix, num)
	status := "AVAILABLE"

	product := models.Product{
		Type:        &req.Type,
		Name:        &codeName,
		Price:       &req.Price,
		Description: &req.Description,
		Status:      &status,
	}

	if file, err := c.FormFile("banner"); err == nil && file != nil {
		if uploadedPath, err := h.Storage.Upload(file); err == nil && uploadedPath != "" {
			product.PathThumb = &uploadedPath
			if scaledPath, sErr := h.Storage.CreateScaledThumbnailFromPath(uploadedPath); sErr == nil && scaledPath != "" {
				product.ImageThumbScale = &scaledPath
			}
		}
	}

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&product).Error; err != nil {
			return err
		}

		var sizesToSave []models.Size
		for _, sz := range req.Sizes {
			if sz.Value != nil {
				nameCopy := sz.Name
				sizesToSave = append(sizesToSave, models.Size{
					ProductID: &product.ID,
					Name:      &nameCopy,
					Value:     sz.Value,
				})
			}
		}

		// Fallback for multipart form data if req.Sizes wasn't bound
		if len(sizesToSave) == 0 {
			for i := 0; i < 30; i++ {
				sName := c.PostForm(fmt.Sprintf("sizes[%d][name]", i))
				sValStr := c.PostForm(fmt.Sprintf("sizes[%d][value]", i))
				if sName != "" && sValStr != "" {
					val, err := strconv.ParseFloat(sValStr, 64)
					if err == nil {
						nameCopy := sName
						sizesToSave = append(sizesToSave, models.Size{
							ProductID: &product.ID,
							Name:      &nameCopy,
							Value:     &val,
						})
					}
				}
			}
		}

		sizesToSave = normalizeProductSizes(req.Type, sizesToSave)
		for _, s := range sizesToSave {
			if err := tx.Create(&s).Error; err != nil {
				return err
			}
		}

		return nil
	})

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.DB.Preload("Sizes").First(&product, product.ID)
	c.JSON(http.StatusOK, gin.H{"success": true, "product": product})
}

func (h *SaleV2Handler) UpdateProduct(c *gin.Context) {
	id := c.Param("id")
	var product models.Product
	if err := h.DB.First(&product, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Product not found"})
		return
	}

	var req struct {
		Price       *int64  `json:"price" form:"price"`
		Description *string `json:"description" form:"description"`
		Type        *string `json:"type" form:"type"`
		Status      *string `json:"status" form:"status"`
		Sizes       []struct {
			Name  string   `json:"name"`
			Value *float64 `json:"value"`
		} `json:"sizes"`
	}

	if err := c.ShouldBind(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var statusAction services.FacebookSyncAction

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if req.Price != nil {
			product.Price = req.Price
		}
		if req.Description != nil {
			product.Description = req.Description
		}
		if req.Type != nil && *req.Type != "" {
			product.Type = req.Type
		}
		if req.Status != nil && *req.Status != "" {
			normalized := strings.ToUpper(strings.TrimSpace(*req.Status))
			if normalized == "AVAILABLE" || normalized == "ON_HOLD" || normalized == "SOLD" {
				currentStatus := ""
				if product.Status != nil {
					currentStatus = *product.Status
				}
				if currentStatus != normalized {
					statusCopy := normalized
					product.Status = &statusCopy
					if normalized == "ON_HOLD" {
						statusAction = services.FBActionHold
					} else if normalized == "AVAILABLE" {
						statusAction = services.FBActionRevert
					} else if normalized == "SOLD" {
						statusAction = services.FBActionSold
					}
				} else if normalized == "ON_HOLD" && product.FBAlbumPhotoID != nil && *product.FBAlbumPhotoID != "" {
					statusAction = services.FBActionHold
				} else if normalized == "AVAILABLE" && (product.FBAlbumPhotoID == nil || *product.FBAlbumPhotoID == "") {
					statusAction = services.FBActionRevert
				}
			}
		}

		if err := tx.Save(&product).Error; err != nil {
			return err
		}

		var sizesToSave []models.Size
		if len(req.Sizes) > 0 {
			for _, sz := range req.Sizes {
				if sz.Value != nil {
					nameCopy := sz.Name
					sizesToSave = append(sizesToSave, models.Size{
						ProductID: &product.ID,
						Name:      &nameCopy,
						Value:     sz.Value,
					})
				}
			}
		} else {
			for i := 0; i < 30; i++ {
				sName := c.PostForm(fmt.Sprintf("sizes[%d][name]", i))
				sValStr := c.PostForm(fmt.Sprintf("sizes[%d][value]", i))
				if sName != "" && sValStr != "" {
					val, err := strconv.ParseFloat(sValStr, 64)
					if err == nil {
						nameCopy := sName
						sizesToSave = append(sizesToSave, models.Size{
							ProductID: &product.ID,
							Name:      &nameCopy,
							Value:     &val,
						})
					}
				}
			}
		}

		if len(sizesToSave) > 0 {
			productType := ""
			if product.Type != nil {
				productType = *product.Type
			}
			sizesToSave = normalizeProductSizes(productType, sizesToSave)

			tx.Where("product_id = ?", product.ID).Delete(&models.Size{})
			for _, s := range sizesToSave {
				tx.Create(&s)
			}
		}
		return nil
	})

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if statusAction != "" && h.FB != nil {
		h.FB.Dispatch(product.ID, statusAction)
	}

	if file, err := c.FormFile("banner"); err == nil && file != nil {
		if uploadedPath, err := h.Storage.Upload(file); err == nil && uploadedPath != "" {
			product.PathThumb = &uploadedPath
			h.DB.Model(&product).Update("path_thumb", uploadedPath)
			if scaledPath, sErr := h.Storage.CreateScaledThumbnailFromPath(uploadedPath); sErr == nil && scaledPath != "" {
				product.ImageThumbScale = &scaledPath
				h.DB.Model(&product).Update("image_thumb_scale", scaledPath)
			}
		}
	}

	h.DB.Preload("Sizes").First(&product, product.ID)
	c.JSON(http.StatusOK, gin.H{"success": true, "product": product})
}

func (h *SaleV2Handler) DestroyProduct(c *gin.Context) {
	id := c.Param("id")
	var product models.Product
	if err := h.DB.First(&product, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Product not found"})
		return
	}

	// Delete both original (path_thumb) and scaled thumbnail (image_thumb_scale) along with detail images
	h.deleteOldProductImages(&product, "", nil)

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		tx.Where("product_id = ?", product.ID).Delete(&models.ProductImage{})
		tx.Where("product_id = ?", product.ID).Delete(&models.Size{})
		return tx.Delete(&product).Error
	})

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *SaleV2Handler) UpdateOrder(c *gin.Context) {
	id := c.Param("id")
	var order models.Order
	// Note: DO NOT preload Products here! GORM tx.Save(&order) would duplicate many2many join rows
	if err := h.DB.First(&order, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}

	var req map[string]interface{}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if val, ok := req["name"].(string); ok {
			order.Name = &val
		}
		if val, ok := req["phone"].(string); ok {
			cleaned := strings.ReplaceAll(val, " ", "")
			order.Phone = &cleaned
		}
		if val, ok := req["address"].(string); ok {
			order.Address = &val
		}
		if val, ok := req["note"].(string); ok {
			order.Note = &val
		}
		if val, ok := req["desc"].(string); ok {
			order.Desc = &val
		}
		if val, ok := req["status"].(string); ok {
			order.Status = &val
		}
		if val, ok := req["is_paid"].(bool); ok {
			order.IsPaid = val
		}
		if val, ok := req["is_freeship"].(bool); ok {
			order.IsFreeship = val
		}
		if val, ok := req["total_amount"].(float64); ok {
			tot := int64(val)
			order.TotalAmount = &tot
		}
		if val, ok := req["deposit_amount"].(float64); ok {
			dep := int64(val)
			order.DepositAmount = &dep
		}
		if val, ok := req["additional_amount"].(float64); ok {
			add := int64(val)
			order.AdditionalAmount = &add
		}
		if val, ok := req["freeship_amount"].(float64); ok {
			order.FreeshipAmount = &val
		}
		if val, ok := req["shipping_fee"].(float64); ok {
			order.ShippingFee = &val
		}
		if !order.IsFreeship {
			zeroFee := float64(0)
			order.ShippingFee = &zeroFee
		} else if order.ShippingFee == nil {
			defFee := float64(15000)
			order.ShippingFee = &defFee
		}

		// Update product prices if provided in products_info first
		_, hasProductsInfo := req["products_info"]
		if prodsInfoRaw, ok := req["products_info"].([]interface{}); ok {
			for _, item := range prodsInfoRaw {
				if infoMap, okMap := item.(map[string]interface{}); okMap {
					if idVal, okID := infoMap["id"]; okID {
						if priceVal, okPrice := infoMap["price"]; okPrice {
							var pid uint
							switch v := idVal.(type) {
							case float64:
								pid = uint(v)
							case int:
								pid = uint(v)
							case int64:
								pid = uint(v)
							}
							var price int64
							switch v := priceVal.(type) {
							case float64:
								price = int64(v)
							case int:
								price = int64(v)
							case int64:
								price = v
							}
							if pid > 0 {
								tx.Model(&models.Product{}).Where("id = ?", pid).Update("price", price)
							}
						}
					}
				}
			}
		}

		// If products are provided in payload, sync associations cleanly while preserving existing created_at
		_, hasProducts := req["products"]
		if prodsRaw, ok := req["products"]; ok {
			var cleanIDs []uint
			seen := make(map[uint]bool)

			if prodList, okList := prodsRaw.([]interface{}); okList {
				for _, item := range prodList {
					var pid uint
					switch v := item.(type) {
					case float64:
						pid = uint(v)
					case int:
						pid = uint(v)
					case int64:
						pid = uint(v)
					}
					if pid > 0 && !seen[pid] {
						seen[pid] = true
						cleanIDs = append(cleanIDs, pid)
					}
				}
			}

			// Fetch existing order_products for this order to preserve created_at of kept products
			var existingOPs []models.OrderProduct
			if err := tx.Where("order_id = ?", order.ID).Order("id ASC").Find(&existingOPs).Error; err != nil {
				return err
			}

			newSet := make(map[uint]bool)
			for _, pid := range cleanIDs {
				newSet[pid] = true
			}

			keptProducts := make(map[uint]bool)
			var idsToDelete []uint
			for _, op := range existingOPs {
				if op.ProductID == nil || !newSet[*op.ProductID] || keptProducts[*op.ProductID] {
					idsToDelete = append(idsToDelete, op.ID)
				} else {
					keptProducts[*op.ProductID] = true
				}
			}

			if len(idsToDelete) > 0 {
				if err := tx.Where("id IN ?", idsToDelete).Delete(&models.OrderProduct{}).Error; err != nil {
					return err
				}
			}

			// Insert only newly added products
			for _, pid := range cleanIDs {
				if !keptProducts[pid] {
					prodID := pid
					op := models.OrderProduct{
						OrderID:   &order.ID,
						ProductID: &prodID,
					}
					if err := tx.Create(&op).Error; err != nil {
						return err
					}
				}
			}
		}

		// Recompute total_amount & final_amount when financial or product fields change
		_, hasTotal := req["total_amount"]
		_, hasAdditional := req["additional_amount"]
		_, hasFreeshipAmt := req["freeship_amount"]
		_, hasShippingFee := req["shipping_fee"]
		_, hasIsFreeship := req["is_freeship"]
		_, hasFinal := req["final_amount"]

		if !hasTotal && (hasProducts || hasProductsInfo || hasAdditional || hasFreeshipAmt) {
			var itemsTotal int64
			tx.Table("order_products").
				Joins("JOIN products ON products.id = order_products.product_id").
				Where("order_products.order_id = ?", order.ID).
				Select("COALESCE(SUM(products.price), 0)").
				Scan(&itemsTotal)
			addAmt := int64(0)
			if order.AdditionalAmount != nil {
				addAmt = *order.AdditionalAmount
			}
			discAmt := int64(0)
			if order.FreeshipAmount != nil {
				discAmt = int64(*order.FreeshipAmount)
			}
			calcTot := itemsTotal + addAmt - discAmt
			if calcTot < 0 {
				calcTot = 0
			}
			order.TotalAmount = &calcTot
		}

		if hasTotal || hasAdditional || hasFreeshipAmt || hasProducts || hasProductsInfo || hasShippingFee || hasIsFreeship || hasFinal {
			tot := int64(0)
			if order.TotalAmount != nil {
				tot = *order.TotalAmount
			}
			ship := int64(0)
			if order.IsFreeship && order.ShippingFee != nil {
				ship = int64(*order.ShippingFee)
			}
			fin := tot - ship
			if fin < 0 {
				fin = 0
			}
			order.FinalAmount = &fin
		} else if order.FinalAmount == nil && order.TotalAmount != nil {
			order.FinalAmount = order.TotalAmount
		}

		// Save order fields omitting associations to prevent join table duplicates
		if err := tx.Omit("Products").Save(&order).Error; err != nil {
			return err
		}

		return nil
	})

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Update product statuses across DB so unlinked products become AVAILABLE and linked products become SOLD
	h.updateProductStatuses()

	// Preload products to return full fresh order
	h.DB.Preload("Products.Images").Preload("Products.Sizes").First(&order, id)
	var uniqueProducts []models.Product
	seen := make(map[uint]bool)
	for _, p := range order.Products {
		if !seen[p.ID] {
			seen[p.ID] = true
			uniqueProducts = append(uniqueProducts, p)
		}
	}
	order.Products = uniqueProducts

	for j := range order.Products {
		h.formatProduct(&order.Products[j])
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "order": order})
}

func (h *SaleV2Handler) DestroyOrder(c *gin.Context) {
	id := c.Param("id")
	h.DB.Where("id = ?", id).Delete(&models.Order{})
	h.DB.Where("order_id = ?", id).Delete(&models.OrderProduct{})
	// Copilot: a deleted order no longer marks the chat as "ordered" nor hides earlier messages.
	h.DB.Model(&models.CopilotConversation{}).Where("last_order_id = ?", id).
		Updates(map[string]interface{}{"last_order_id": nil, "last_order_at": nil})
	h.updateProductStatuses()
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *SaleV2Handler) updateProductStatuses() {
	var oldSoldIDs []uint
	h.DB.Model(&models.Product{}).Where("status = 'SOLD'").Pluck("id", &oldSoldIDs)

	h.DB.Exec("UPDATE products SET status = 'AVAILABLE' WHERE status != 'ON_HOLD'")
	h.DB.Exec("UPDATE products SET status = 'SOLD' WHERE id IN (SELECT DISTINCT product_id FROM order_products)")

	var newSoldIDs []uint
	h.DB.Model(&models.OrderProduct{}).Distinct("product_id").Pluck("product_id", &newSoldIDs)

	if h.FB != nil {
		oldMap := make(map[uint]bool)
		for _, id := range oldSoldIDs {
			oldMap[id] = true
		}
		newMap := make(map[uint]bool)
		for _, id := range newSoldIDs {
			newMap[id] = true
		}

		for _, id := range newSoldIDs {
			if !oldMap[id] {
				h.FB.Dispatch(id, services.FBActionSold)
			}
		}
		for _, id := range oldSoldIDs {
			if !newMap[id] {
				h.FB.Dispatch(id, services.FBActionRevert)
			}
		}
	}
}


func (h *SaleV2Handler) ConsumerDetail(c *gin.Context) {
	id := c.Param("id")
	var consumer models.Consumer
	if err := h.DB.First(&consumer, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Consumer not found"})
		return
	}
	c.JSON(http.StatusOK, consumer)
}

func (h *SaleV2Handler) DashboardStats(c *gin.Context) {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil || loc == nil {
		loc = time.FixedZone("Asia/Ho_Chi_Minh", 7*3600)
	}

	now := time.Now().In(loc)
	startOfMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	endOfMonth := startOfMonth.AddDate(0, 1, 0).Add(-time.Nanosecond)

	prevMonthDate := startOfMonth.AddDate(0, -1, 0)
	startOfPrevMonth := time.Date(prevMonthDate.Year(), prevMonthDate.Month(), 1, 0, 0, 0, 0, loc)
	endOfPrevMonth := startOfPrevMonth.AddDate(0, 1, 0).Add(-time.Nanosecond)

	// All orders
	var allOrdersCount int64
	var allOrdersRevenue int64
	h.DB.Model(&models.Order{}).Count(&allOrdersCount)
	h.DB.Model(&models.Order{}).Select("COALESCE(SUM(COALESCE(final_amount, total_amount, 0)), 0)").Scan(&allOrdersRevenue)

	type TypeStat struct {
		Type   string `json:"type"`
		Status string `json:"status"`
		Count  int64  `json:"count"`
	}
	var allTypeStats []TypeStat
	h.DB.Model(&models.Product{}).Select("type, status, count(*) as count").Group("type, status").Scan(&allTypeStats)

	// New/Hold orders
	var newOrdersCount int64
	var newOrdersRevenue int64
	h.DB.Model(&models.Order{}).Where("status IN ('NEW', 'ON HOLD')").Count(&newOrdersCount)
	h.DB.Model(&models.Order{}).Where("status IN ('NEW', 'ON HOLD')").Select("COALESCE(SUM(COALESCE(final_amount, total_amount, 0)), 0)").Scan(&newOrdersRevenue)

	// Current Month
	var curMonthOrdersCount int64
	var curMonthOrdersRevenue int64
	h.DB.Model(&models.Order{}).Where("created_at BETWEEN ? AND ?", startOfMonth, endOfMonth).Count(&curMonthOrdersCount)
	h.DB.Model(&models.Order{}).Where("created_at BETWEEN ? AND ?", startOfMonth, endOfMonth).Select("COALESCE(SUM(COALESCE(final_amount, total_amount, 0)), 0)").Scan(&curMonthOrdersRevenue)

	type SoldTypeStat struct {
		Type  string `json:"type"`
		Count int64  `json:"count"`
	}
	var currentTypeStats []SoldTypeStat
	h.DB.Table("products").
		Joins("JOIN order_products ON products.id = order_products.product_id").
		Joins("JOIN orders ON orders.id = order_products.order_id").
		Where("COALESCE(order_products.created_at, orders.created_at) BETWEEN ? AND ? AND products.status = 'SOLD'", startOfMonth, endOfMonth).
		Select("products.type, count(*) as count").
		Group("products.type").
		Scan(&currentTypeStats)

	// Prev Month
	var prevMonthOrdersCount int64
	var prevMonthOrdersRevenue int64
	h.DB.Model(&models.Order{}).Where("created_at BETWEEN ? AND ?", startOfPrevMonth, endOfPrevMonth).Count(&prevMonthOrdersCount)
	h.DB.Model(&models.Order{}).Where("created_at BETWEEN ? AND ?", startOfPrevMonth, endOfPrevMonth).Select("COALESCE(SUM(COALESCE(final_amount, total_amount, 0)), 0)").Scan(&prevMonthOrdersRevenue)

	var prevTypeStats []SoldTypeStat
	h.DB.Table("products").
		Joins("JOIN order_products ON products.id = order_products.product_id").
		Joins("JOIN orders ON orders.id = order_products.order_id").
		Where("COALESCE(order_products.created_at, orders.created_at) BETWEEN ? AND ? AND products.status = 'SOLD'", startOfPrevMonth, endOfPrevMonth).
		Select("products.type, count(*) as count").
		Group("products.type").
		Scan(&prevTypeStats)

	// Order counts by status
	type OrderCount struct {
		Status string `json:"status"`
		Count  int64  `json:"count"`
	}
	var orderCounts []OrderCount
	h.DB.Model(&models.Order{}).Select("status, count(*) as count").Group("status").Scan(&orderCounts)

	// Monthly Sales (last 12 months)
	sub12Months := now.AddDate(0, -12, 0)
	type MonthlySale struct {
		Month       string `json:"month"`
		Number      int64  `json:"number"`
		FinalAmount int64  `json:"final_amount"`
	}
	var monthlySales []MonthlySale
	h.DB.Model(&models.Order{}).
		Select("DATE_FORMAT(created_at, '%Y-%m') as month, count(*) as number, COALESCE(sum(COALESCE(final_amount, total_amount, 0)), 0) as final_amount").
		Where("created_at >= ?", sub12Months).
		Group("month").
		Order("month ASC").
		Scan(&monthlySales)

	c.JSON(http.StatusOK, gin.H{
		"new_orders_count":     newOrdersCount,
		"new_orders_revenue":   newOrdersRevenue,
		"month_orders_count":   curMonthOrdersCount,
		"month_orders_revenue": curMonthOrdersRevenue,
		"all": gin.H{
			"total_orders":  allOrdersCount,
			"total_revenue": allOrdersRevenue,
			"type_stats":    allTypeStats,
		},
		"current_month": gin.H{
			"total_orders":  curMonthOrdersCount,
			"total_revenue": curMonthOrdersRevenue,
			"type_stats":    currentTypeStats,
		},
		"prev_month": gin.H{
			"total_orders":  prevMonthOrdersCount,
			"total_revenue": prevMonthOrdersRevenue,
			"type_stats":    prevTypeStats,
		},
		"order_counts":  orderCounts,
		"monthly_sales": monthlySales,

		// Flat keys for backwards compatibility:
		"total_orders":  allOrdersCount,
		"total_revenue": allOrdersRevenue,
		"type_stats":    allTypeStats,
	})
}

func (h *SaleV2Handler) UploadSessions(c *gin.Context) {
	type RawSession struct {
		SessionID string    `json:"session_id"`
		CreatedAt time.Time `json:"created_at"`
	}

	var rawSessions []RawSession
	h.DB.Model(&models.ProductUploadLog{}).
		Select("session_id, MIN(created_at) as created_at").
		Group("session_id").
		Order("created_at DESC").
		Scan(&rawSessions)

	if len(rawSessions) == 0 {
		c.JSON(http.StatusOK, gin.H{"sessions": []interface{}{}})
		return
	}

	var sessionIDs []string
	for _, s := range rawSessions {
		sessionIDs = append(sessionIDs, s.SessionID)
	}

	type ProductStat struct {
		SessionID string `json:"session_id"`
		Type      string `json:"type"`
		Status    string `json:"status"`
		Count     int    `json:"count"`
	}

	var stats []ProductStat
	h.DB.Table("product_upload_logs").
		Joins("JOIN products ON products.id = product_upload_logs.product_id").
		Where("product_upload_logs.session_id IN ?", sessionIDs).
		Select("product_upload_logs.session_id, products.type, products.status, count(*) as count").
		Group("product_upload_logs.session_id, products.type, products.status").
		Scan(&stats)

	statsMap := make(map[string][]ProductStat)
	for _, st := range stats {
		statsMap[st.SessionID] = append(statsMap[st.SessionID], st)
	}

	type SessionOut struct {
		SessionID     string         `json:"session_id"`
		CreatedAt     string         `json:"created_at"`
		TotalProducts int            `json:"total_products"`
		SoldProducts  int            `json:"sold_products"`
		TypeBreakdown map[string]int `json:"type_breakdown"`
	}

	var sessions []SessionOut
	for _, s := range rawSessions {
		total := 0
		sold := 0
		breakdown := make(map[string]int)

		for _, st := range statsMap[s.SessionID] {
			total += st.Count
			if st.Status == "SOLD" {
				sold += st.Count
			}
			if st.Type != "" {
				breakdown[st.Type] += st.Count
			}
		}

		sessions = append(sessions, SessionOut{
			SessionID:     s.SessionID,
			CreatedAt:     s.CreatedAt.Format("2006-01-02 15:04:05"),
			TotalProducts: total,
			SoldProducts:  sold,
			TypeBreakdown: breakdown,
		})
	}

	c.JSON(http.StatusOK, gin.H{"sessions": sessions})
}

func (h *SaleV2Handler) UploadSessionProducts(c *gin.Context) {
	sessionID := c.Param("id")
	if sessionID == "" {
		sessionID = c.Param("sessionId")
	}

	var logs []models.ProductUploadLog
	h.DB.Table("product_upload_logs").
		Where("product_upload_logs.session_id = ?", sessionID).
		Joins("LEFT JOIN products ON products.id = product_upload_logs.product_id").
		Preload("Product.Images").
		Preload("Product.Sizes").
		Order("CASE WHEN products.status = 'SOLD' THEN 0 ELSE 1 END, product_upload_logs.id ASC").
		Find(&logs)

	for i := range logs {
		if logs[i].Product != nil {
			h.formatProduct(logs[i].Product)
		}
	}

	c.JSON(http.StatusOK, gin.H{"logs": logs})
}

func (h *SaleV2Handler) ProductsByLatestUpload(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "60"))
	if limit < 1 {
		limit = 60
	}
	offset := (page - 1) * limit

	subQuery := "(SELECT product_id, MAX(created_at) as latest_upload FROM product_upload_logs WHERE product_id IS NOT NULL GROUP BY product_id) as upload_summary"

	query := h.DB.Model(&models.Product{}).
		Joins("LEFT JOIN " + subQuery + " ON upload_summary.product_id = products.id").
		Where("products.path_thumb IS NOT NULL AND products.path_thumb != ''")

	if status := c.Query("status"); status != "" {
		query = query.Where("products.status = ?", status)
	}
	if pType := c.Query("type"); pType != "" {
		query = query.Where("products.type = ?", pType)
	}

	var total int64
	query.Count(&total)

	var products []models.Product
	query.Select("products.*, upload_summary.latest_upload").
		Preload("Images").
		Preload("Sizes").
		Order("COALESCE(upload_summary.latest_upload, products.created_at) DESC").
		Limit(limit).
		Offset(offset).
		Find(&products)

	for i := range products {
		h.formatProduct(&products[i])
	}

	c.JSON(http.StatusOK, LaravelPagination{
		CurrentPage: page,
		Data:        products,
		From:        offset + 1,
		LastPage:    int(math.Ceil(float64(total) / float64(limit))),
		PerPage:     limit,
		To:          offset + len(products),
		Total:       total,
	})
}

func (h *SaleV2Handler) SoldByDate(c *gin.Context) {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil || loc == nil {
		loc = time.FixedZone("Asia/Ho_Chi_Minh", 7*3600)
	}

	type ActualRow struct {
		Date         string `json:"date"`
		Total        int    `json:"total"`
		TotalRevenue int64  `json:"total_revenue"`
		Types        string `json:"types"`
	}

	var actualRows []ActualRow
	h.DB.Table("order_products").
		Joins("JOIN products ON products.id = order_products.product_id").
		Joins("JOIN orders ON orders.id = order_products.order_id").
		Select("DATE_FORMAT(COALESCE(order_products.created_at, orders.created_at), '%Y-%m-%d') as date, COUNT(*) as total, COALESCE(SUM(products.price), 0) as total_revenue, GROUP_CONCAT(products.type ORDER BY products.type SEPARATOR ',') as types").
		Group("DATE_FORMAT(COALESCE(order_products.created_at, orders.created_at), '%Y-%m-%d')").
		Scan(&actualRows)

	if len(actualRows) == 0 {
		c.JSON(http.StatusOK, gin.H{"dates": []interface{}{}})
		return
	}

	type OrderAdjRow struct {
		Date string  `json:"date"`
		Adj  float64 `json:"adj"`
	}
	var adjRows []OrderAdjRow
	h.DB.Table("orders").
		Select("DATE_FORMAT(orders.created_at, '%Y-%m-%d') as date, COALESCE(SUM(COALESCE(additional_amount, 0) - COALESCE(freeship_amount, 0) - CASE WHEN is_freeship THEN COALESCE(shipping_fee, 0) ELSE 0 END), 0) as adj").
		Where("EXISTS (SELECT 1 FROM order_products WHERE order_products.order_id = orders.id)").
		Group("DATE_FORMAT(orders.created_at, '%Y-%m-%d')").
		Scan(&adjRows)

	adjMap := make(map[string]int64)
	for _, a := range adjRows {
		adjMap[a.Date] = int64(a.Adj)
	}

	actualMap := make(map[string]ActualRow)
	var earliestStr string
	for _, r := range actualRows {
		r.TotalRevenue += adjMap[r.Date]
		if r.TotalRevenue < 0 {
			r.TotalRevenue = 0
		}
		actualMap[r.Date] = r
		if earliestStr == "" || r.Date < earliestStr {
			earliestStr = r.Date
		}
	}

	earliest, err := time.ParseInLocation("2006-01-02", earliestStr, loc)
	if err != nil {
		earliest = time.Now().In(loc).AddDate(0, -1, 0)
	}

	today := time.Now().In(loc)
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)

	type DateOut struct {
		Date          string         `json:"date"`
		Total         int            `json:"total"`
		TotalRevenue  int64          `json:"total_revenue"`
		TypeBreakdown map[string]int `json:"type_breakdown"`
		IsEmpty       bool           `json:"is_empty"`
	}

	var allDates []DateOut
	for d := today; !d.Before(earliest); d = d.AddDate(0, 0, -1) {
		dateStr := d.Format("2006-01-02")
		if row, ok := actualMap[dateStr]; ok {
			breakdown := make(map[string]int)
			if row.Types != "" {
				for _, t := range strings.Split(row.Types, ",") {
					t = strings.TrimSpace(t)
					if t != "" {
						breakdown[t]++
					}
				}
			}
			allDates = append(allDates, DateOut{
				Date:          dateStr,
				Total:         row.Total,
				TotalRevenue:  row.TotalRevenue,
				TypeBreakdown: breakdown,
				IsEmpty:       false,
			})
		} else {
			allDates = append(allDates, DateOut{
				Date:          dateStr,
				Total:         0,
				TotalRevenue:  0,
				TypeBreakdown: make(map[string]int),
				IsEmpty:       true,
			})
		}
	}

	c.JSON(http.StatusOK, gin.H{"dates": allDates})
}

func (h *SaleV2Handler) SoldByDateProducts(c *gin.Context) {
	date := c.Param("date")
	var products []models.Product

	h.DB.Table("products").
		Joins("JOIN order_products ON order_products.product_id = products.id").
		Joins("JOIN orders ON orders.id = order_products.order_id").
		Where("DATE_FORMAT(COALESCE(order_products.created_at, orders.created_at), '%Y-%m-%d') = ?", date).
		Select("products.*").
		Preload("Images").
		Preload("Sizes").
		Order("COALESCE(order_products.created_at, orders.created_at) DESC").
		Find(&products)

	for i := range products {
		h.formatProduct(&products[i])
	}

	c.JSON(http.StatusOK, gin.H{"products": products})
}

func (h *SaleV2Handler) UploadLogs(c *gin.Context) {
	sessionIdsParam := c.Query("session_ids")
	if sessionIdsParam != "" {
		sIDs := strings.Split(sessionIdsParam, ",")
		var logs []models.ProductUploadLog
		h.DB.Where("session_id IN ?", sIDs).Find(&logs)
		c.JSON(http.StatusOK, logs)
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	offset := (page - 1) * limit

	var total int64
	h.DB.Model(&models.ProductUploadLog{}).Count(&total)

	var logs []models.ProductUploadLog
	h.DB.Preload("Product.Images").Preload("Product.Sizes").Order("id DESC").Limit(limit).Offset(offset).Find(&logs)

	for i := range logs {
		if logs[i].Product != nil {
			h.formatProduct(logs[i].Product)
		}
	}

	c.JSON(http.StatusOK, LaravelPagination{
		CurrentPage: page,
		Data:        logs,
		From:        offset + 1,
		LastPage:    int(math.Ceil(float64(total) / float64(limit))),
		PerPage:     limit,
		To:          offset + len(logs),
		Total:       total,
	})
}

// CloudinarySign returns signed params so the browser can upload images directly to Cloudinary.
func (h *SaleV2Handler) CloudinarySign(c *gin.Context) {
	if h.Storage == nil || h.Storage.CloudName == "" || h.Storage.APISecret == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "Cloudinary is not configured"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": h.Storage.SignDirectUpload()})
}

// UploadSmartGroup accepts a main image and optional detail images and dispatches a background job
func (h *SaleV2Handler) UploadSmartGroup(c *gin.Context) {
	sessionID := c.DefaultPostForm("session_id", fmt.Sprintf("SMART_%d", time.Now().UnixNano()))
	pType := c.DefaultPostForm("type", "TROUSERS")

	var mainStoredPath, mainFileName string
	var detailPaths []string

	if mainURL := strings.TrimSpace(c.PostForm("main_url")); mainURL != "" {
		// Preferred flow: the browser already uploaded the images straight to Cloudinary
		// (see CloudinarySign), so only URLs reach this server.
		if !h.Storage.IsOwnCloudinaryURL(mainURL) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid main image URL"})
			return
		}
		mainStoredPath = mainURL
		mainFileName = strings.TrimSpace(c.PostForm("main_name"))
		if mainFileName == "" {
			mainFileName = filepath.Base(mainURL)
		}
		for _, u := range c.PostFormArray("detail_urls") {
			u = strings.TrimSpace(u)
			if u == "" {
				continue
			}
			if !h.Storage.IsOwnCloudinaryURL(u) {
				c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid detail image URL"})
				return
			}
			detailPaths = append(detailPaths, u)
		}
	} else {
		// Legacy flow: image files posted to this server, which forwards them to Cloudinary.
		mainFile, err := c.FormFile("main")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Main image is required"})
			return
		}
		mainFileName = mainFile.Filename

		mainStoredPath, err = h.Storage.Upload(mainFile)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": fmt.Sprintf("Failed to store main image: %v", err)})
			return
		}

		form, err := c.MultipartForm()
		if err == nil && form != nil {
			for key, files := range form.File {
				if strings.HasPrefix(key, "details") {
					for _, f := range files {
						if path, err := h.Storage.Upload(f); err == nil && path != "" {
							detailPaths = append(detailPaths, path)
						}
					}
				}
			}
		}
	}

	// Dispatch Job into in-process Queue Channel
	job := SmartUploadJob{
		SessionID:        sessionID,
		OriginalFileName: mainFileName,
		MainImagePath:    mainStoredPath,
		DetailPaths:      detailPaths,
		ProductType:      pType,
	}

	select {
	case h.UploadQueue <- job:
	default:
		go func() { h.UploadQueue <- job }()
	}

	c.JSON(http.StatusOK, gin.H{
		"success":    true,
		"session_id": sessionID,
		"status":     "DISPATCHED",
	})
}

// deleteOldProductImages removes both physical files (Cloudinary & local) and database records of old images for a product
func (h *SaleV2Handler) deleteOldProductImages(product *models.Product, newMainPath string, newDetailPaths []string) {
	if product == nil || product.ID == 0 {
		return
	}

	// Build a set of new paths that must NOT be deleted
	newPaths := make(map[string]bool)
	if newMainPath != "" {
		newPaths[newMainPath] = true
		newPaths[filepath.Base(newMainPath)] = true
	}
	for _, p := range newDetailPaths {
		if p != "" {
			newPaths[p] = true
			newPaths[filepath.Base(p)] = true
		}
	}

	// Query existing product images
	var oldImages []models.ProductImage
	h.DB.Where("product_id = ?", product.ID).Find(&oldImages)

	// Collect all old paths to clean up
	var pathsToDelete []string
	if product.PathThumb != nil && *product.PathThumb != "" {
		pathsToDelete = append(pathsToDelete, *product.PathThumb)
	}
	if product.ImageThumbScale != nil && *product.ImageThumbScale != "" {
		pathsToDelete = append(pathsToDelete, *product.ImageThumbScale)
	}
	for _, img := range oldImages {
		if img.FilePath != "" {
			pathsToDelete = append(pathsToDelete, img.FilePath)
		}
	}

	// Remove physical files
	var cloudinaryIDs []string
	for _, rawPath := range pathsToDelete {
		trimmed := strings.TrimSpace(rawPath)
		if trimmed == "" || newPaths[trimmed] || newPaths[filepath.Base(trimmed)] {
			continue
		}

		// Cloudinary asset
		if pid := services.ExtractPublicID(trimmed); pid != "" {
			cloudinaryIDs = append(cloudinaryIDs, pid)
		}

		// Local filesystem
		cleanLoc := strings.TrimLeft(trimmed, "/")
		if strings.HasPrefix(cleanLoc, "storage/") {
			cleanLoc = strings.TrimPrefix(cleanLoc, "storage/")
		}
		candidates := []string{
			trimmed,
			filepath.Join(".", strings.TrimLeft(trimmed, "/")),
			filepath.Join("./storage/sale", filepath.Base(cleanLoc)),
			filepath.Join("./storage", cleanLoc),
			filepath.Join("./public/storage", cleanLoc),
		}
		for _, cand := range candidates {
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				_ = os.Remove(cand)
				break
			}
		}
	}

	// Delete from Cloudinary if configured
	if len(cloudinaryIDs) > 0 && h.Storage != nil {
		_, _ = h.Storage.DeleteFromCloudinary(cloudinaryIDs)
	}

	// Delete old records in product_images table
	h.DB.Where("product_id = ?", product.ID).Delete(&models.ProductImage{})
}

// extractProductCodeNumber returns the digits of the first "<prefix><digits>" code in text.
// The prefix must not be glued to a preceding letter, so brand text such as
// "CONCEPTS 1ONE" is not read as code "TS1".
func extractProductCodeNumber(text, prefix string) string {
	re := regexp.MustCompile(fmt.Sprintf(`(?i)(?:^|[^\p{L}])%s\s*(\d+)`, regexp.QuoteMeta(prefix)))
	m := re.FindStringSubmatch(text)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

// processSmartUploadJob processes OCR recognition and product image attachment in background
func (h *SaleV2Handler) processSmartUploadJob(job SmartUploadJob) {
	// Reclaim memory immediately after heavy OCR and image manipulation
	defer debug.FreeOSMemory()

	// 1. Init Log (Step 1 start)
	logRecord := models.ProductUploadLog{
		SessionID: job.SessionID,
		FileName:  job.OriginalFileName,
		FilePath:  job.MainImagePath,
		Status:    "PROCESSING",
		Message:   strPtr("Step 1: Recognition & Product Search..."),
	}
	h.DB.Create(&logRecord)

	// 2. STEP 1: RECOGNITION & FIND PRODUCT
	var detectedText string
	var ocrErr error
	if h.Vision != nil {
		detectedText, ocrErr = h.Vision.ExtractTextFromImage(job.MainImagePath)
		if ocrErr != nil {
			log.Printf("[smart-upload] OCR failed for %s (%s): %v", job.OriginalFileName, job.MainImagePath, ocrErr)
		}
	}
	if strings.TrimSpace(detectedText) == "" {
		detectedText = job.OriginalFileName
	} else {
		detectedText = detectedText + " " + job.OriginalFileName
	}

	// A. Extract Code based on category prefix
	prefix := job.ProductType
	if p, ok := ProductKeyTypes[job.ProductType]; ok {
		prefix = p
	}

	code := extractProductCodeNumber(detectedText, prefix)
	if code == "" {
		errMsg := fmt.Sprintf("Không detect được mã sản phẩm (%s...) từ ảnh hoặc tên file.", prefix)
		if ocrErr != nil {
			errMsg = fmt.Sprintf("OCR lỗi, không đọc được chữ trong ảnh: %v", ocrErr)
			if r := []rune(errMsg); len(r) > 240 {
				errMsg = string(r[:240])
			}
		}
		h.DB.Model(&models.ProductUploadLog{}).
			Where("session_id = ? AND file_path = ?", job.SessionID, job.MainImagePath).
			Updates(map[string]interface{}{
				"status":        "ERROR",
				"detected_text": detectedText,
				"message":       errMsg,
			})
		return
	}
	candidateName := strings.ToUpper(prefix + code)

	// B. Extract Price
	var price int64
	rePrice := regexp.MustCompile(`(?i)(\d+)\s*k\b`)
	pMatches := rePrice.FindStringSubmatch(detectedText)
	if len(pMatches) >= 2 {
		if val, err := strconv.ParseInt(pMatches[1], 10, 64); err == nil {
			price = val * 1000
		}
	}

	// Fallback to default category price if price is 0
	if price == 0 {
		categoryMap := map[string]int64{
			"TROUSERS": 180000,
			"BLAZER":   280000,
			"GILE":     120000,
		}
		if defPrice, ok := categoryMap[job.ProductType]; ok {
			price = defPrice
		}
	}

	// C. Search Existing Product
	var existing models.Product
	if err := h.DB.Where("type = ? AND name = ?", job.ProductType, candidateName).First(&existing).Error; err != nil {
		errMsg := fmt.Sprintf("Sản phẩm mã (%s) không tồn tại. Vui lòng tạo sp trước.", candidateName)
		h.DB.Model(&models.ProductUploadLog{}).
			Where("session_id = ? AND file_path = ?", job.SessionID, job.MainImagePath).
			Updates(map[string]interface{}{
				"status":        "ERROR",
				"product_code":  candidateName,
				"detected_text": detectedText,
				"message":       errMsg,
			})
		return
	}

	// Delete old main & detail images (physical files + database records)
	h.deleteOldProductImages(&existing, job.MainImagePath, job.DetailPaths)

	// Update product record: Price & thumbnail (overwrite with new main image)
	if price > 0 {
		existing.Price = &price
	}
	// If product was ON_HOLD, uploading fresh photos via Smart Upload automatically makes it AVAILABLE again
	if existing.Status != nil && *existing.Status == "ON_HOLD" {
		avail := "AVAILABLE"
		existing.Status = &avail
	}
	existing.PathThumb = &job.MainImagePath
	if scaledPath, sErr := h.Storage.CreateScaledThumbnailFromPath(job.MainImagePath); sErr == nil && scaledPath != "" {
		existing.ImageThumbScale = &scaledPath
	} else {
		existing.ImageThumbScale = nil
	}
	h.DB.Save(&existing)

	// Step 2: Attaching images
	prodIDInt := int(existing.ID)
	priceFloat := float64(price)
	h.DB.Model(&models.ProductUploadLog{}).
		Where("session_id = ? AND file_path = ?", job.SessionID, job.MainImagePath).
		Updates(map[string]interface{}{
			"product_code":  candidateName,
			"product_id":    prodIDInt,
			"amount":        priceFloat,
			"detected_text": detectedText,
			"message":       "Step 2: Attaching images...",
		})

	// Attach Main Image as a detail
	h.DB.Create(&models.ProductImage{
		ProductID: existing.ID,
		FilePath:  job.MainImagePath,
		IsMain:    true,
	})

	// Attach Detail Images
	for _, dPath := range job.DetailPaths {
		if dPath != "" {
			h.DB.Create(&models.ProductImage{
				ProductID: existing.ID,
				FilePath:  dPath,
				IsMain:    false,
			})
		}
	}

	// Log Success
	h.DB.Model(&models.ProductUploadLog{}).
		Where("session_id = ? AND file_path = ?", job.SessionID, job.MainImagePath).
		Updates(map[string]interface{}{
			"status":  "SUCCESS",
			"message": "Xử lý thành công (2 bước)",
		})

	// Sync to Catalog Page only (Main Page Album A is updated via explicit Re-sync or 1 AM nightly reorder)
	if h.FB != nil {
		h.FB.Dispatch(existing.ID, services.FBActionCreateCatalogOnly)
	}
}

// CleanupImages scans storage for orphaned images and removes them safely
func (h *SaleV2Handler) CleanupImages(c *gin.Context) {
	// 1. Query whitelist of in-use images:
	// - Products with status AVAILABLE
	// - Products with status SOLD where order is not COMPLETED or created within the last 60 days
	var activeThumbs []string
	h.DB.Raw(`
		SELECT DISTINCT p.path_thumb 
		FROM products p 
		LEFT JOIN order_products op ON p.id = op.product_id 
		LEFT JOIN orders o ON op.order_id = o.id 
		WHERE p.path_thumb IS NOT NULL AND p.path_thumb != ''
		  AND (p.status = 'AVAILABLE' OR (p.status = 'SOLD' AND (o.status != 'COMPLETED' OR o.created_at >= NOW() - INTERVAL 60 DAY)))
	`).Scan(&activeThumbs)

	var activeScaleThumbs []string
	h.DB.Raw(`
		SELECT DISTINCT p.image_thumb_scale 
		FROM products p 
		LEFT JOIN order_products op ON p.id = op.product_id 
		LEFT JOIN orders o ON op.order_id = o.id 
		WHERE p.image_thumb_scale IS NOT NULL AND p.image_thumb_scale != ''
		  AND (p.status = 'AVAILABLE' OR (p.status = 'SOLD' AND (o.status != 'COMPLETED' OR o.created_at >= NOW() - INTERVAL 60 DAY)))
	`).Scan(&activeScaleThumbs)

	var activeDetailImages []string
	h.DB.Raw(`
		SELECT DISTINCT pi.file_path 
		FROM product_images pi 
		JOIN products p ON pi.product_id = p.id 
		LEFT JOIN order_products op ON p.id = op.product_id 
		LEFT JOIN orders o ON op.order_id = o.id 
		WHERE pi.file_path IS NOT NULL AND pi.file_path != ''
		  AND (p.status = 'AVAILABLE' OR (p.status = 'SOLD' AND (o.status != 'COMPLETED' OR o.created_at >= NOW() - INTERVAL 60 DAY)))
	`).Scan(&activeDetailImages)

	usedFiles := make(map[string]bool)
	cleanAndAdd := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		base := filepath.Base(p)
		if base != "" && base != "." {
			usedFiles[base] = true
		}
	}

	for _, p := range activeThumbs {
		cleanAndAdd(p)
	}
	for _, p := range activeScaleThumbs {
		cleanAndAdd(p)
	}
	for _, p := range activeDetailImages {
		cleanAndAdd(p)
	}

	// 2. Scan local storage directory ./storage/sale
	storageDir := "./storage/sale"
	// Render's disk is ephemeral and images live on Cloudinary, so a missing local directory is
	// normal: report it and still run the Cloudinary cleanup.
	entries, err := os.ReadDir(storageDir)
	localError := ""
	if err != nil {
		localError = fmt.Sprintf("Directory %s not found or unreadable: %v", storageDir, err)
	}

	deletedCount := 0
	skippedRecent := 0
	var reclaimedBytes int64 = 0
	safeThreshold := 24 * time.Hour

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		filename := entry.Name()
		filePath := filepath.Join(storageDir, filename)

		info, err := entry.Info()
		if err != nil {
			continue
		}

		// Skip files modified in last 24h for safety
		if time.Since(info.ModTime()) < safeThreshold {
			skippedRecent++
			continue
		}

		if !usedFiles[filename] {
			size := info.Size()
			if err := os.Remove(filePath); err == nil {
				deletedCount++
				reclaimedBytes += size
			}
		}
	}

	dryRun := c.Query("dry_run") == "1" || os.Getenv("CLOUDINARY_CLEANUP_ENABLED") != "true"
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "500"))
	cloud := h.cleanupSoldProductImages(dryRun, limit)

	// Orphan sweep: a dry run (?dry_run=1) is answered synchronously so it can be inspected;
	// the real sweep runs in the background and the previous run's result is returned.
	var orphans *OrphanSweepResult
	if c.Query("dry_run") == "1" {
		orphans = h.sweepOrphanCloudinaryAssets(true)
	} else {
		orphans = h.startOrphanSweep(dryRun)
	}

	c.JSON(http.StatusOK, gin.H{
		"success":         true,
		"cloudinary":      cloud,
		"orphans":         orphans,
		"local_error":     localError,
		"scanned_files":   len(entries),
		"deleted_files":   deletedCount,
		"skipped_recent":  skippedRecent,
		"used_images_db":  len(usedFiles),
		"reclaimed_mb":    fmt.Sprintf("%.2f MB", float64(reclaimedBytes)/(1024*1024)),
		"reclaimed_bytes": reclaimedBytes,
		"message":         "Image cleanup executed successfully",
	})
}

type CreateExpenseInput struct {
	Description string  `json:"description"`
	Amount      float64 `json:"amount"`
	EntryDate   string  `json:"entry_date"`
}

func (h *SaleV2Handler) Expenses(c *gin.Context) {
	month := strings.TrimSpace(c.Query("month"))
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	limit := 20
	offset := (page - 1) * limit

	tx := h.DB.Model(&models.Expense{})
	if month != "" {
		var filterTime time.Time
		var parseErr error
		if len(month) >= 10 {
			filterTime, parseErr = time.Parse("2006-01-02", month[:10])
		} else if len(month) >= 7 {
			filterTime, parseErr = time.Parse("2006-01", month[:7])
		} else {
			parseErr = fmt.Errorf("invalid month")
		}

		if parseErr == nil {
			tx = tx.Where("YEAR(entry_date) = ? AND MONTH(entry_date) = ?", filterTime.Year(), int(filterTime.Month()))
		}
	}

	var totalCount int64
	tx.Count(&totalCount)

	var totalAmount float64
	tx.Session(&gorm.Session{}).Select("COALESCE(SUM(amount), 0)").Scan(&totalAmount)

	var expenses []models.Expense
	if err := tx.Session(&gorm.Session{}).
		Order("entry_date DESC, created_at DESC, id DESC").
		Offset(offset).
		Limit(limit).
		Find(&expenses).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch expenses"})
		return
	}

	if expenses == nil {
		expenses = []models.Expense{}
	}

	c.JSON(http.StatusOK, gin.H{
		"expenses": gin.H{
			"data":         expenses,
			"total":        totalCount,
			"per_page":     limit,
			"current_page": page,
		},
		"total": totalAmount,
	})
}

func (h *SaleV2Handler) StoreExpense(c *gin.Context) {
	var input CreateExpenseInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	input.Description = strings.TrimSpace(input.Description)
	if input.Description == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Description is required"})
		return
	}
	if input.Amount <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Amount must be greater than 0"})
		return
	}

	entryDate := strings.TrimSpace(input.EntryDate)
	if entryDate == "" {
		entryDate = time.Now().Format("2006-01-02")
	} else {
		if len(entryDate) >= 10 {
			if t, err := time.Parse("2006-01-02", entryDate[:10]); err == nil {
				entryDate = t.Format("2006-01-02")
			}
		}
	}

	expense := models.Expense{
		Description: input.Description,
		Amount:      input.Amount,
		EntryDate:   entryDate,
	}

	if err := h.DB.Create(&expense).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create expense"})
		return
	}

	c.JSON(http.StatusOK, expense)
}

func (h *SaleV2Handler) DestroyExpense(c *gin.Context) {
	id := c.Param("id")
	if err := h.DB.Delete(&models.Expense{}, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete expense"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// ==========================================
// Category & Facebook Album Management APIs
// ==========================================

func (h *SaleV2Handler) Categories(c *gin.Context) {
	var categories []models.Category
	if err := h.DB.Order("id ASC").Find(&categories).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch categories"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": categories})
}

type UpdateCategoryInput struct {
	Name      *string `json:"name"`
	FBAlbumID *string `json:"fb_album_id"`
	IsActive  *bool   `json:"is_active"`
}

func (h *SaleV2Handler) UpdateCategory(c *gin.Context) {
	id := c.Param("id")
	var cat models.Category
	if err := h.DB.First(&cat, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Category not found"})
		return
	}

	var input UpdateCategoryInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if input.Name != nil {
		cat.Name = strings.TrimSpace(*input.Name)
	}
	if input.FBAlbumID != nil {
		cleanAlbumID := strings.TrimSpace(*input.FBAlbumID)
		if cleanAlbumID == "" {
			cat.FBAlbumID = nil
		} else {
			cat.FBAlbumID = &cleanAlbumID
		}
	}
	if input.IsActive != nil {
		cat.IsActive = *input.IsActive
	}

	if err := h.DB.Save(&cat).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update category"})
		return
	}

	c.JSON(http.StatusOK, cat)
}

type StoreCategoryInput struct {
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	FBAlbumID *string `json:"fb_album_id"`
}

func (h *SaleV2Handler) StoreCategory(c *gin.Context) {
	var input StoreCategoryInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	code := strings.ToUpper(strings.TrimSpace(input.Code))
	name := strings.TrimSpace(input.Name)
	if code == "" || name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Code and Name are required"})
		return
	}

	cat := models.Category{
		Code:     code,
		Name:     name,
		IsActive: true,
	}
	if input.FBAlbumID != nil && strings.TrimSpace(*input.FBAlbumID) != "" {
		alb := strings.TrimSpace(*input.FBAlbumID)
		cat.FBAlbumID = &alb
	}

	if err := h.DB.Create(&cat).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create category: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, cat)
}

func (h *SaleV2Handler) FacebookAlbums(c *gin.Context) {
	if h.FB == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Facebook service not configured"})
		return
	}
	pageID := c.Query("page_id")
	albums, err := h.FB.GetPageAlbums(pageID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": albums})
}

type CreateAlbumInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (h *SaleV2Handler) CreateFacebookAlbum(c *gin.Context) {
	if h.FB == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Facebook service not configured"})
		return
	}
	var input CreateAlbumInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid input"})
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Album name is required"})
		return
	}

	albumID, err := h.FB.CreateAlbum(h.FB.MainPageID, name, input.Description)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"id": albumID, "name": name})
}

func (h *SaleV2Handler) ManualSyncProductAlbum(c *gin.Context) {
	id := c.Param("id")
	var product models.Product
	if err := h.DB.Preload("Sizes").Preload("Images").First(&product, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Product not found"})
		return
	}

	if product.Type == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Product has no category/type"})
		return
	}

	var cat models.Category
	if err := h.DB.Where("code = ? AND is_active = true", *product.Type).First(&cat).Error; err != nil || cat.FBAlbumID == nil || *cat.FBAlbumID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No FB Album mapped for category " + *product.Type})
		return
	}

	thumb := product.BestQualityThumb()
	if thumb == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Product has no thumbnail image"})
		return
	}

	// Delete previous album photo if existing
	if product.FBAlbumPhotoID != nil && *product.FBAlbumPhotoID != "" {
		_ = h.FB.RemoveProductPhotoFromAlbum(*product.FBAlbumPhotoID)
	}

	catalogPostID := ""
	if product.FBPostID != nil {
		catalogPostID = *product.FBPostID
	}
	caption := h.FB.BuildAlbumPhotoCaption(&product, catalogPostID)

	photoID, err := h.FB.UploadProductPhotoToAlbum(*cat.FBAlbumID, thumb, caption)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to upload photo: " + err.Error()})
		return
	}

	h.DB.Model(&models.Product{}).Where("id = ?", product.ID).Update("fb_album_photo_id", photoID)
	c.JSON(http.StatusOK, gin.H{
		"success":            true,
		"fb_album_photo_id":  photoID,
		"album_id":           *cat.FBAlbumID,
	})
}

type CategoryPostInfo struct {
	ID             uint   `json:"id"`
	Code           string `json:"code"`
	Name           string `json:"name"`
	FBAlbumID      string `json:"fb_album_id"`
	AlbumURL       string `json:"album_url"`
	AvailableCount int64  `json:"available_count"`
}

func (h *SaleV2Handler) FacebookPostInit(c *gin.Context) {
	var categories []models.Category
	if err := h.DB.Where("is_active = true").Order("id ASC").Find(&categories).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch categories"})
		return
	}

	var results []CategoryPostInfo
	for _, cat := range categories {
		var count int64
		h.DB.Model(&models.Product{}).
			Where("type = ? AND (status = 'AVAILABLE' OR status = '' OR status IS NULL)", cat.Code).
			Where(`(path_thumb IS NOT NULL AND path_thumb != '') 
				OR (image_thumb_scale IS NOT NULL AND image_thumb_scale != '') 
				OR EXISTS (SELECT 1 FROM product_images WHERE product_images.product_id = products.id AND product_images.file_path != '')`).
			Count(&count)

		albumID := ""
		albumURL := ""
		if cat.FBAlbumID != nil && *cat.FBAlbumID != "" {
			albumID = *cat.FBAlbumID
			albumURL = "https://www.facebook.com/media/set/?set=a." + albumID
		}

		results = append(results, CategoryPostInfo{
			ID:             cat.ID,
			Code:           cat.Code,
			Name:           cat.Name,
			FBAlbumID:      albumID,
			AlbumURL:       albumURL,
			AvailableCount: count,
		})
	}

	// Suggest current season / upcoming holiday
	now := time.Now()
	month := now.Month()
	suggestedEvent := "Mùa Thu Đông – Se lạnh cuối năm"
	if month == 11 || month == 12 {
		suggestedEvent = "Giáng Sinh (Noel) & Mùa đông cuối năm"
	} else if month == 1 || month == 2 {
		suggestedEvent = "Tết Nguyên Đán & Du xuân đầu năm"
	} else if month >= 4 && month <= 7 {
		suggestedEvent = "Mùa Hè Thu năng động"
	}

	c.JSON(http.StatusOK, gin.H{
		"categories":      results,
		"suggested_event": suggestedEvent,
		"end_card_url":    "https://res.cloudinary.com/leq5n17r/image/upload/fl_strip_profile,q_auto:good,f_jpg/v1794836672/sale/1794836670476969000_ummmmmmm.jpg",
	})
}

func (h *SaleV2Handler) FacebookCategoryProducts(c *gin.Context) {
	pType := strings.TrimSpace(c.Query("type"))
	if pType == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Type parameter is required"})
		return
	}

	limit := 120
	var products []models.Product
	subQuery := "(SELECT product_id, DATE_FORMAT(MAX(created_at), '%Y-%m-%d %H:%i:%s') as latest_upload FROM product_upload_logs WHERE product_id IS NOT NULL GROUP BY product_id) as upload_summary"

	err := h.DB.Model(&models.Product{}).
		Joins("LEFT JOIN " + subQuery + " ON upload_summary.product_id = products.id").
		Preload("Sizes").Preload("Images").
		Where("products.type = ? AND (products.status = 'AVAILABLE' OR products.status = '' OR products.status IS NULL)", pType).
		Where(`(products.path_thumb IS NOT NULL AND products.path_thumb != '') 
			OR (products.image_thumb_scale IS NOT NULL AND products.image_thumb_scale != '') 
			OR EXISTS (SELECT 1 FROM product_images WHERE product_images.product_id = products.id AND product_images.file_path != '')`).
		Select("products.*, upload_summary.latest_upload").
		Order("COALESCE(upload_summary.latest_upload, products.created_at) DESC, products.id DESC").
		Limit(limit).
		Find(&products).Error

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch products"})
		return
	}

	type ProductItem struct {
		ID       uint          `json:"id"`
		Name     string        `json:"name"`
		Type     string        `json:"type"`
		Price    int64         `json:"price"`
		ThumbURL string        `json:"thumb_url"`
		Sizes    []models.Size `json:"sizes"`
		Status   string        `json:"status"`
	}

	var items []ProductItem
	mediaBase := h.Cfg.MediaBaseURL
	if !strings.HasSuffix(mediaBase, "/") {
		mediaBase += "/"
	}

	for _, p := range products {
		// Preview image: prefer scaled thumbnail (DisplayThumb: image_thumb_scale) for fast rendering
		thumb := p.DisplayThumb()
		if thumb == "" {
			thumb = p.BestQualityThumb()
		}
		if thumb == "" {
			continue
		}
		if !strings.HasPrefix(thumb, "http://") && !strings.HasPrefix(thumb, "https://") {
			thumb = mediaBase + strings.TrimPrefix(thumb, "storage/")
		}
		if p.ImageThumbScale == nil || *p.ImageThumbScale == "" {
			thumb = services.GridThumbURL(thumb) // preview only; never the 2-3 MB original
		}
		name := ""
		if p.Name != nil {
			name = *p.Name
		}
		typ := ""
		if p.Type != nil {
			typ = *p.Type
		}
		price := int64(0)
		if p.Price != nil {
			price = *p.Price
		}
		status := "AVAILABLE"
		if p.Status != nil && *p.Status != "" {
			status = *p.Status
		}

		items = append(items, ProductItem{
			ID:       p.ID,
			Name:     name,
			Type:     typ,
			Price:    price,
			ThumbURL: thumb,
			Sizes:    p.Sizes,
			Status:   status,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"data":  items,
		"count": len(items),
	})
}

type GenerateContentInput struct {
	CategoryCode string `json:"category_code"`
	CategoryName string `json:"category_name"`
	AlbumURL     string `json:"album_url"`
	IncludeEvent bool   `json:"include_event"`
	EventName    string `json:"event_name"`
	UseTemplate  bool   `json:"use_template"`
}

func (h *SaleV2Handler) FacebookGenerateContent(c *gin.Context) {
	var input GenerateContentInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if input.AlbumURL == "" && input.CategoryCode != "" {
		var cat models.Category
		if err := h.DB.Where("code = ?", input.CategoryCode).First(&cat).Error; err == nil && cat.FBAlbumID != nil && *cat.FBAlbumID != "" {
			input.AlbumURL = "https://www.facebook.com/media/set/?set=a." + *cat.FBAlbumID
		}
	}

	req := services.ContentGenerationRequest{
		CategoryCode: input.CategoryCode,
		CategoryName: input.CategoryName,
		AlbumURL:     input.AlbumURL,
		IncludeEvent: input.IncludeEvent,
		EventName:    input.EventName,
		UseTemplate:  input.UseTemplate,
	}

	content, err := h.AIContent.GeneratePostContent(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate content: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"content": content,
	})
}

type PublishMainPostInput struct {
	Message        string `json:"message"`
	ProductIDs     []uint `json:"product_ids"`
	IncludeEndCard bool   `json:"include_end_card"`
	CategoryCode   string `json:"category_code"`
	AlbumURL       string `json:"album_url"`
}

func (h *SaleV2Handler) FacebookPublishMainPost(c *gin.Context) {
	var input PublishMainPostInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if strings.TrimSpace(input.Message) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Nội dung bài viết không được để trống"})
		return
	}

	if len(input.ProductIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Vui lòng chọn ít nhất 1 sản phẩm để đăng"})
		return
	}

	if len(input.ProductIDs) > 120 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Số lượng ảnh vượt quá giới hạn tối đa 120 ảnh"})
		return
	}

	// Fetch products and preserve exact order of ProductIDs
	var products []models.Product
	h.DB.Preload("Images").Where("id IN ?", input.ProductIDs).Find(&products)
	prodMap := make(map[uint]models.Product)
	for _, p := range products {
		prodMap[p.ID] = p
	}

	var photoPaths []string
	mediaBase := h.Cfg.MediaBaseURL
	if !strings.HasSuffix(mediaBase, "/") {
		mediaBase += "/"
	}

	for _, id := range input.ProductIDs {
		p, exists := prodMap[id]
		if !exists {
			continue
		}
		thumb := p.BestQualityThumb()
		if thumb == "" {
			continue
		}
		if !strings.HasPrefix(thumb, "http://") && !strings.HasPrefix(thumb, "https://") {
			thumb = mediaBase + strings.TrimPrefix(thumb, "storage/")
		}
		photoPaths = append(photoPaths, thumb)
	}

	if len(photoPaths) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Không tìm thấy ảnh hợp lệ cho các sản phẩm đã chọn"})
		return
	}

	// Prepare optional end-card photo with album link caption
	var endCard *services.FeedPhotoItem
	if input.IncludeEndCard {
		albumURL := input.AlbumURL
		if albumURL == "" && input.CategoryCode != "" {
			var cat models.Category
			if err := h.DB.Where("code = ?", input.CategoryCode).First(&cat).Error; err == nil && cat.FBAlbumID != nil && *cat.FBAlbumID != "" {
				albumURL = "https://www.facebook.com/media/set/?set=a." + *cat.FBAlbumID
			}
		}
		caption := "👉 Để xem thêm sp và check sp còn hàng tại:\n" + albumURL
		endCard = &services.FeedPhotoItem{
			Path:    "https://res.cloudinary.com/leq5n17r/image/upload/fl_strip_profile,q_auto:good,f_jpg/v1794836672/sale/1794836670476969000_ummmmmmm.jpg",
			Caption: caption,
		}
	}

	postID, err := h.FB.CreateMainPageFeedPost(input.Message, photoPaths, endCard)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Lỗi khi đăng bài lên Facebook: " + err.Error()})
		return
	}

	totalCount := len(photoPaths)
	if endCard != nil {
		totalCount++
	}

	c.JSON(http.StatusOK, gin.H{
		"success":  true,
		"post_id":  postID,
		"post_url": "https://www.facebook.com/" + postID,
		"count":    totalCount,
	})
}

// ResyncCategoryAlbum triggers a resumable manual album resync for a specific category
func (h *SaleV2Handler) ResyncCategoryAlbum(c *gin.Context) {
	if h.FB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Facebook service not initialized"})
		return
	}
	var input struct {
		CategoryCode string `json:"category_code" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "category_code is required"})
		return
	}

	job, err := h.FB.StartCategoryAlbumResync(input.CategoryCode, "MANUAL")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"job":     job,
	})
}

// AlbumResyncStatus returns recent/active album resync jobs
func (h *SaleV2Handler) AlbumResyncStatus(c *gin.Context) {
	catCode := strings.TrimSpace(c.Query("category_code"))
	var jobs []models.AlbumResyncJob
	q := h.DB.Model(&models.AlbumResyncJob{}).Order("id DESC").Limit(10)
	if catCode != "" {
		q = q.Where("category_code = ?", catCode)
	}
	if err := q.Find(&jobs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"jobs": jobs,
	})
}

// CancelAlbumResync cancels an active or paused album resync job
func (h *SaleV2Handler) CancelAlbumResync(c *gin.Context) {
	if h.FB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Facebook service not initialized"})
		return
	}
	idStr := c.Param("id")
	idVal, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil || idVal == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid job ID"})
		return
	}
	if err := h.FB.CancelAlbumResyncJob(uint(idVal)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// SkipDeleteAlbumResync skips the remaining delete phase and moves the job to upload
func (h *SaleV2Handler) SkipDeleteAlbumResync(c *gin.Context) {
	if h.FB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Facebook service not initialized"})
		return
	}
	idVal, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || idVal == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid job ID"})
		return
	}
	if err := h.FB.SkipAlbumResyncDelete(uint(idVal)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// ResumeAlbumResync force-resumes a PAUSED_LIMIT album resync job immediately
func (h *SaleV2Handler) ResumeAlbumResync(c *gin.Context) {
	if h.FB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Facebook service not initialized"})
		return
	}
	idStr := c.Param("id")
	idVal, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil || idVal == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid job ID"})
		return
	}
	if err := h.FB.ForceResumeAlbumResyncJob(uint(idVal)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}




