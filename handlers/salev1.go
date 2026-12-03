package handlers

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"sale-app/config"
	"sale-app/models"
	"sale-app/services"

	"github.com/flosch/pongo2/v6"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var (
	ProductTypes = []string{
		"TROUSERS",
		"JACKET",
		"SHIRT",
		"BLAZER",
		"TIE",
		"GILE",
		"BELT",
		"POLO SHIRT",
		"HAT",
		"SUIT",
	}

	ProductKeyTypes = map[string]string{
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

	SizeList = []string{
		"VAI",
		"NGỰC",
		"EO",
		"DÀI ÁO",
		"DÀI ÁO SAU",
		"DÀI TAY",
		"EO QUẦN",
		"ĐÁY",
		"ĐÙI",
		"DÀI QUẦN",
		"ỐNG",
		"DƯ LAI",
	}

	MappingSizes = map[string]string{
		"VAI":        "V",
		"NGỰC":       "N",
		"EO":         "E",
		"DÀI ÁO":     "D",
		"DÀI ÁO SAU": "DS",
		"DÀI TAY":    "DT",
		"EO QUẦN":    "E",
		"ĐÁY":        "ĐA",
		"ĐÙI":        "Đ",
		"DÀI QUẦN":   "D",
		"ỐNG":        "Ô",
		"DƯ LAI":     "L",
	}
)

func strPtr(s string) *string {
	return &s
}

func strVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func getDisplayThumb(p *models.Product) string {
	if p.ImageThumbScale != nil && *p.ImageThumbScale != "" {
		return *p.ImageThumbScale
	}
	if p.PathThumb != nil {
		return *p.PathThumb
	}
	return ""
}

func int64Ptr(n int64) *int64 {
	return &n
}

func int64Val(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func float64Ptr(f float64) *float64 {
	return &f
}

func float64Val(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func init() {
	// Register pongo2 filter: number_format
	_ = pongo2.RegisterFilter("number_format", func(in *pongo2.Value, param *pongo2.Value) (*pongo2.Value, *pongo2.Error) {
		val := in.Integer()
		if in.IsFloat() {
			val = int(in.Float())
		}
		formatted := formatNumberWithCommas(int64(val))
		return pongo2.AsValue(formatted), nil
	})

	// Register pongo2 filter: img_url
	_ = pongo2.RegisterFilter("img_url", func(in *pongo2.Value, param *pongo2.Value) (*pongo2.Value, *pongo2.Error) {
		path := in.String()
		if path == "" {
			return pongo2.AsValue(""), nil
		}
		if strings.Contains(path, "tadimedia.vn") {
			path = strings.Replace(path, "www.tadimedia.vn", "vintagealwaystrue.id.vn", 1)
			path = strings.Replace(path, "tadimedia.vn", "vintagealwaystrue.id.vn", 1)
		}
		if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
			return pongo2.AsValue(services.DeliveryURL(path)), nil
		}
		clean := strings.TrimLeft(path, "/")
		baseURL := os.Getenv("MEDIA_BASE_URL")
		if baseURL == "" {
			baseURL = "https://res.cloudinary.com/leq5n17r/image/upload/"
		}
		if strings.HasPrefix(clean, "storage/") {
			clean = strings.TrimPrefix(clean, "storage/")
		}
		return pongo2.AsValue(services.DeliveryURL(baseURL + clean)), nil
	})
}

func resolveImgURL(path string) string {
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
	baseURL := os.Getenv("MEDIA_BASE_URL")
	if baseURL == "" {
		baseURL = "https://res.cloudinary.com/leq5n17r/image/upload/"
	}
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	if strings.HasPrefix(clean, "storage/") {
		clean = strings.TrimPrefix(clean, "storage/")
	}
	return services.DeliveryURL(baseURL + clean)
}

func formatNumberWithCommas(n int64) string {
	in := strconv.FormatInt(n, 10)
	var out []byte
	isNegative := false
	if strings.HasPrefix(in, "-") {
		isNegative = true
		in = in[1:]
	}
	for i, c := range in {
		if i > 0 && (len(in)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, byte(c))
	}
	if isNegative {
		return "-" + string(out)
	}
	return string(out)
}

type CaptureProductItem struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type CaptureOrderPayload struct {
	ID       uint                 `json:"id"`
	Name     string               `json:"name"`
	Phone    string               `json:"phone"`
	Address  string               `json:"address"`
	Note     string               `json:"note"`
	Total    int64                `json:"total"`
	Deposit  int64                `json:"deposit"`
	Final    int64                `json:"final"`
	IsPaid   bool                 `json:"is_paid"`
	Products []CaptureProductItem `json:"products"`
}

type SaleV1Handler struct {
	DB          *gorm.DB
	Cfg         *config.Config
	Storage     *services.StorageService
	FB          *services.FacebookService
	templateSet *pongo2.TemplateSet
}

func NewSaleV1Handler(db *gorm.DB, cfg *config.Config) *SaleV1Handler {
	templatePath := "./templates/sale"
	if _, err := os.Stat(templatePath); os.IsNotExist(err) {
		templatePath = "../templates/sale"
	}
	loader := pongo2.MustNewLocalFileSystemLoader(templatePath)
	ts := pongo2.NewSet("sale_templates", loader)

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

	return &SaleV1Handler{
		DB:          db,
		Cfg:         cfg,
		Storage:     services.NewStorageService(),
		FB:          services.NewFacebookService(db, fbPageID, fbPageToken, mediaBase, fbMainPageID, fbMainPageToken),
		templateSet: ts,
	}
}

func (h *SaleV1Handler) render(c *gin.Context, templateName string, ctx pongo2.Context) {
	tpl, err := h.templateSet.FromFile(templateName)
	if err != nil {
		c.String(http.StatusInternalServerError, "Template error: %v", err)
		return
	}
	out, err := tpl.Execute(ctx)
	if err != nil {
		c.String(http.StatusInternalServerError, "Render error: %v", err)
		return
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, out)
}

type PaginationData struct {
	CurrentPage int
	PrevPage    int
	NextPage    int
	LastPage    int
	PerPage     int
	Total       int64
	From        int64
	To          int64
}

// 1. Home / Dashboard
func (h *SaleV1Handler) Home(c *gin.Context) {
	var totalOrder int64
	var totalFinalPrice float64
	h.DB.Model(&models.Order{}).Count(&totalOrder)
	h.DB.Model(&models.Order{}).Select("COALESCE(SUM(COALESCE(final_amount, total_amount, 0)), 0)").Scan(&totalFinalPrice)

	type TypeStat struct {
		Type   string
		Status string
		Count  int64
	}
	var typeStats []TypeStat
	h.DB.Table("products").
		Select("type, status, count(id) as count").
		Where("path_thumb IS NOT NULL AND path_thumb != ''").
		Group("type, status").
		Scan(&typeStats)

	soldMap := make(map[string]int64)
	availMap := make(map[string]int64)
	var totalSold, totalAvail int64
	for _, s := range typeStats {
		if s.Status == "SOLD" {
			soldMap[s.Type] = s.Count
			totalSold += s.Count
		} else if s.Status == "AVAILABLE" {
			availMap[s.Type] = s.Count
			totalAvail += s.Count
		}
	}

	type ProductRow struct {
		Type      string
		Sold      int64
		Available int64
	}
	var typeProductRows []ProductRow
	for _, t := range ProductTypes {
		typeProductRows = append(typeProductRows, ProductRow{
			Type:      t,
			Sold:      soldMap[t],
			Available: availMap[t],
		})
	}

	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		loc = time.FixedZone("UTC+7", 7*3600)
	}
	now := time.Now().In(loc)
	startOfMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	endOfMonth := startOfMonth.AddDate(0, 1, 0).Add(-time.Second)

	var currentTotalOrder int64
	var currentTotalFinalPrice float64
	h.DB.Model(&models.Order{}).Where("created_at BETWEEN ? AND ?", startOfMonth, endOfMonth).Count(&currentTotalOrder)
	h.DB.Model(&models.Order{}).Where("created_at BETWEEN ? AND ?", startOfMonth, endOfMonth).Select("COALESCE(SUM(COALESCE(final_amount, total_amount, 0)), 0)").Scan(&currentTotalFinalPrice)

	prevMonth := now.AddDate(0, -1, 0)
	startOfPrevMonth := time.Date(prevMonth.Year(), prevMonth.Month(), 1, 0, 0, 0, 0, loc)
	endOfPrevMonth := startOfPrevMonth.AddDate(0, 1, 0).Add(-time.Second)

	var prevTotalOrder int64
	var prevTotalFinalPrice float64
	h.DB.Model(&models.Order{}).Where("created_at BETWEEN ? AND ?", startOfPrevMonth, endOfPrevMonth).Count(&prevTotalOrder)
	h.DB.Model(&models.Order{}).Where("created_at BETWEEN ? AND ?", startOfPrevMonth, endOfPrevMonth).Select("COALESCE(SUM(COALESCE(final_amount, total_amount, 0)), 0)").Scan(&prevTotalFinalPrice)

	type MonthProductStat struct {
		Type   string
		Status string
		Number int64
	}

	getMonthSold := func(start, end time.Time) map[string]int64 {
		var stats []MonthProductStat
		h.DB.Table("products").
			Select("products.type, products.status, count(products.id) as number").
			Joins("JOIN order_products ON products.id = order_products.product_id").
			Joins("JOIN orders ON orders.id = order_products.order_id").
			Where("orders.created_at BETWEEN ? AND ?", start, end).
			Group("products.type, products.status").
			Scan(&stats)

		sold := make(map[string]int64)
		for _, s := range stats {
			if s.Status == "SOLD" {
				sold[s.Type] = s.Number
			}
		}
		return sold
	}

	curSold := getMonthSold(startOfMonth, endOfMonth)
	prevSold := getMonthSold(startOfPrevMonth, endOfPrevMonth)

	var curProductRows []ProductRow
	var prevProductRows []ProductRow
	for _, t := range ProductTypes {
		curProductRows = append(curProductRows, ProductRow{
			Type: t,
			Sold: curSold[t],
		})
		prevProductRows = append(prevProductRows, ProductRow{
			Type: t,
			Sold: prevSold[t],
		})
	}

	type MonthlyOrder struct {
		Month       string
		Number      int64
		FinalAmount float64
	}
	var orderByMonth []MonthlyOrder
	h.DB.Table("orders").
		Select("DATE_FORMAT(created_at, '%Y-%m') as month, count(id) as number, COALESCE(SUM(COALESCE(final_amount, total_amount, 0)), 0) as final_amount").
		Group("month").
		Order("month ASC").
		Scan(&orderByMonth)

	h.render(c, "index.html", pongo2.Context{
		"current_route":              "home",
		"total_order":                totalOrder,
		"total_final_price":          int64(totalFinalPrice),
		"type_product_rows":          typeProductRows,
		"total_sold":                 totalSold,
		"total_available":            totalAvail,
		"previous_total_order":       prevTotalOrder,
		"previous_total_final_price": int64(prevTotalFinalPrice),
		"prev_product_rows":          prevProductRows,
		"current_total_order":        currentTotalOrder,
		"current_total_final_price":  int64(currentTotalFinalPrice),
		"current_product_rows":       curProductRows,
		"order_by_month":             orderByMonth,
	})
}

// 2. Products table
func (h *SaleV1Handler) Products(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	perPage := 40
	if c.Query("showAll") == "true" {
		perPage = 500
	}

	search := c.Query("search")
	selectedType := c.Query("type")
	selectedStatus := c.Query("status")
	fromSearchKey := c.Query("from_search_key")
	fromSearchVal := c.Query("from_search_value")
	toSearchVal := c.Query("to_search_value")
	soldFrom := c.Query("sold_from")
	soldTo := c.Query("sold_to")

	query := h.DB.Model(&models.Product{}).Preload("Sizes").Order("status ASC, id DESC")

	if search != "" {
		names := strings.Split(search, ",")
		query = query.Where(func(db *gorm.DB) *gorm.DB {
			sub := db
			for i, name := range names {
				clean := strings.TrimSpace(name)
				if clean != "" {
					if i == 0 {
						sub = sub.Where("name LIKE ?", "%"+clean+"%")
					} else {
						sub = sub.Or("name LIKE ?", "%"+clean+"%")
					}
				}
			}
			return sub
		}(h.DB))
	}

	if selectedType != "" {
		query = query.Where("type = ?", selectedType)
	}
	if selectedStatus != "" {
		query = query.Where("status = ?", selectedStatus)
	}

	// Size filter using EXISTS subquery to avoid join collisions and duplication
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

	applySizeFilter(fromSearchKey, fromSearchVal, toSearchVal)

	if soldFrom != "" && soldTo != "" {
		query = query.Joins("JOIN order_products ON products.id = order_products.product_id").
			Joins("JOIN orders ON orders.id = order_products.order_id").
			Where("COALESCE(order_products.created_at, orders.created_at) BETWEEN ? AND ?", soldFrom+" 00:00:00", soldTo+" 23:59:59")
	}

	var total int64
	query.Count(&total)

	offset := (page - 1) * perPage
	var products []models.Product
	query.Offset(offset).Limit(perPage).Find(&products)

	type ProductView struct {
		ID              uint
		Type            string
		Name            string
		Price           int64
		DisplayThumb    string
		PathThumb       string
		Description     string
		Status          string
		SizeFormatted   string
		PriceFormattedK string
	}
	var productViews []ProductView
	for _, p := range products {
		pPrice := int64Val(p.Price)
		sizeStr := formatProductSizes(&p)
		priceK := fmt.Sprintf("%gk", float64(pPrice)/1000)
		productViews = append(productViews, ProductView{
			ID:              p.ID,
			Type:            strVal(p.Type),
			Name:            strVal(p.Name),
			Price:           pPrice,
			DisplayThumb:    getDisplayThumb(&p),
			PathThumb:       strVal(p.PathThumb),
			Description:     strVal(p.Description),
			Status:          strVal(p.Status),
			SizeFormatted:   sizeStr,
			PriceFormattedK: priceK,
		})
	}

	lastPage := int(math.Ceil(float64(total) / float64(perPage)))
	if lastPage < 1 {
		lastPage = 1
	}
	from := int64(offset + 1)
	if from > total {
		from = total
	}
	to := int64(offset + len(products))

	h.render(c, "products.html", pongo2.Context{
		"current_route":     "products",
		"products":          productViews,
		"product_types":     ProductTypes,
		"size_list":         SizeList,
		"search":            search,
		"selected_type":     selectedType,
		"selected_status":   selectedStatus,
		"from_search_key":   fromSearchKey,
		"from_search_value": fromSearchVal,
		"to_search_value":   toSearchVal,
		"sold_from":         soldFrom,
		"sold_to":           soldTo,
		"pagination": PaginationData{
			CurrentPage: page,
			PrevPage:    page - 1,
			NextPage:    page + 1,
			LastPage:    lastPage,
			PerPage:     perPage,
			Total:       total,
			From:        from,
			To:          to,
		},
	})
}

// 3. Available Products grid
func (h *SaleV1Handler) AvailableProducts(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	perPage := 60
	if c.Query("showAll") == "true" {
		perPage = 500
	}

	search := c.Query("search")
	selectedType := c.Query("type")
	fromSearchKey := c.Query("from_search_key")
	fromSearchVal := c.Query("from_search_value")
	toSearchVal := c.Query("to_search_value")
	fromSearchKey2 := c.Query("from_search_key_2")
	fromSearchVal2 := c.Query("from_search_value_2")
	toSearchVal2 := c.Query("to_search_value_2")

	query := h.DB.Model(&models.Product{}).Preload("Sizes").
		Where("status = 'AVAILABLE' AND path_thumb IS NOT NULL AND path_thumb != ''").
		Order("id DESC")

	if search != "" {
		names := strings.Split(search, ",")
		query = query.Where(func(db *gorm.DB) *gorm.DB {
			sub := db
			for i, name := range names {
				clean := strings.TrimSpace(name)
				if clean != "" {
					if i == 0 {
						sub = sub.Where("name LIKE ?", "%"+clean+"%")
					} else {
						sub = sub.Or("name LIKE ?", "%"+clean+"%")
					}
				}
			}
			return sub
		}(h.DB))
	}

	if selectedType != "" {
		query = query.Where("type = ?", selectedType)
	}

	// Size filter using EXISTS subquery to avoid join collisions and duplication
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

	applySizeFilter(fromSearchKey, fromSearchVal, toSearchVal)

	applySizeFilter(fromSearchKey2, fromSearchVal2, toSearchVal2)

	var total int64
	query.Count(&total)

	offset := (page - 1) * perPage
	var products []models.Product
	query.Offset(offset).Limit(perPage).Find(&products)

	type ProductView struct {
		ID            uint
		Name          string
		Price         int64
		DisplayThumb  string
		PathThumb     string
		FBPostID      string
		SizeFormatted string
	}
	var productViews []ProductView
	for _, p := range products {
		sizeStr := formatProductSizes(&p)
		productViews = append(productViews, ProductView{
			ID:            p.ID,
			Name:          strVal(p.Name),
			Price:         int64Val(p.Price),
			DisplayThumb:  getDisplayThumb(&p),
			PathThumb:     strVal(p.PathThumb),
			FBPostID:      strVal(p.FBPostID),
			SizeFormatted: sizeStr,
		})
	}

	lastPage := int(math.Ceil(float64(total) / float64(perPage)))
	if lastPage < 1 {
		lastPage = 1
	}
	from := int64(offset + 1)
	if from > total {
		from = total
	}
	to := int64(offset + len(products))

	h.render(c, "available-products.html", pongo2.Context{
		"current_route":       "available_products",
		"products":            productViews,
		"product_types":       ProductTypes,
		"size_list":           SizeList,
		"search":              search,
		"selected_type":       selectedType,
		"from_search_key":     fromSearchKey,
		"from_search_value":   fromSearchVal,
		"to_search_value":     toSearchVal,
		"from_search_key_2":   fromSearchKey2,
		"from_search_value_2": fromSearchVal2,
		"to_search_value_2":   toSearchVal2,
		"pagination": PaginationData{
			CurrentPage: page,
			PrevPage:    page - 1,
			NextPage:    page + 1,
			LastPage:    lastPage,
			PerPage:     perPage,
			Total:       total,
			From:        from,
			To:          to,
		},
	})
}

// 4. Product Detail & Update
func (h *SaleV1Handler) ProductDetail(c *gin.Context) {
	id := c.Param("id")

	if c.Request.Method == "POST" {
		var p models.Product
		if err := h.DB.First(&p, id).Error; err != nil {
			c.String(http.StatusNotFound, "Product not found")
			return
		}

		p.Name = strPtr(c.PostForm("name"))
		oldType := strVal(p.Type)
		p.Type = strPtr(c.PostForm("type"))
		price, _ := strconv.ParseInt(c.PostForm("price"), 10, 64)
		p.Price = int64Ptr(price)
		p.Description = strPtr(c.PostForm("description"))
		p.Color = strPtr(c.PostForm("color"))
		p.Fabric = strPtr(c.PostForm("fabric"))
		p.DetailFabric = strPtr(c.PostForm("detail_fabric"))
		p.Title = strPtr(c.PostForm("title"))

		if file, err := c.FormFile("banner"); err == nil && file != nil {
			if uploadedPath, err := h.Storage.Upload(file); err == nil && uploadedPath != "" {
				p.PathThumb = strPtr(uploadedPath)
				if scaledPath, sErr := h.Storage.CreateScaledThumbnailFromPath(uploadedPath); sErr == nil && scaledPath != "" {
					p.ImageThumbScale = strPtr(scaledPath)
				}
			}
		}

		if oldType != *p.Type {
			var latest models.Product
			h.DB.Where("type = ?", *p.Type).Order("id DESC").First(&latest)
			prefix := ProductKeyTypes[*p.Type]
			re := regexp.MustCompile(`\d+`)
			num := 1
			if latest.Name != nil {
				if m := re.FindString(*latest.Name); m != "" {
					if n, err := strconv.Atoi(m); err == nil {
						num = n + 1
					}
				}
			}
			p.Name = strPtr(fmt.Sprintf("%s%d", prefix, num))
		}

		h.DB.Save(&p)

		// Update sizes
		sizeNames := c.PostFormArray("size_names[]")
		sizeValues := c.PostFormArray("size_values[]")
		h.DB.Where("product_id = ?", p.ID).Delete(&models.Size{})
		for i, name := range sizeNames {
			if i < len(sizeValues) && sizeValues[i] != "" {
				val, err := strconv.ParseFloat(sizeValues[i], 64)
				if err == nil && val > 0 {
					pID := p.ID
					h.DB.Create(&models.Size{
						ProductID: &pID,
						Name:      strPtr(name),
						Value:     float64Ptr(val),
					})
				}
			}
		}

		backRoute := c.PostForm("backRoute")
		if backRoute != "" {
			c.Redirect(http.StatusFound, backRoute)
			return
		}
		c.Redirect(http.StatusFound, "/sale/product/"+id)
		return
	}

	var product models.Product
	if err := h.DB.Preload("Sizes").First(&product, id).Error; err != nil {
		c.String(http.StatusNotFound, "Product not found")
		return
	}

	type SizeInput struct {
		Name  string
		Value string
	}
	var col1, col2 []SizeInput
	sizeMap := make(map[string]float64)
	for _, s := range product.Sizes {
		if s.Name != nil && s.Value != nil {
			sizeMap[*s.Name] = *s.Value
		}
	}

	for i, name := range SizeList {
		valStr := ""
		if v, ok := sizeMap[name]; ok && v > 0 {
			valStr = fmt.Sprintf("%g", v)
		}
		item := SizeInput{Name: name, Value: valStr}
		if i < 6 {
			col1 = append(col1, item)
		} else {
			col2 = append(col2, item)
		}
	}

	h.render(c, "product-detail.html", pongo2.Context{
		"current_route": "products",
		"product": gin.H{
			"ID":           product.ID,
			"Name":         strVal(product.Name),
			"Type":         strVal(product.Type),
			"Price":        int64Val(product.Price),
			"PathThumb":    strVal(product.PathThumb),
			"Description":  strVal(product.Description),
			"Color":        strVal(product.Color),
			"Fabric":       strVal(product.Fabric),
			"DetailFabric": strVal(product.DetailFabric),
			"Title":        strVal(product.Title),
			"Status":       strVal(product.Status),
		},
		"product_types":    ProductTypes,
		"size_inputs_col1": col1,
		"size_inputs_col2": col2,
		"back_route":       c.Request.Referer(),
	})
}

// 5. Product Create
func (h *SaleV1Handler) ProductCreate(c *gin.Context) {
	if c.Request.Method == "POST" {
		pType := c.PostForm("type")
		price, _ := strconv.ParseInt(c.PostForm("price"), 10, 64)
		desc := c.PostForm("description")

		var latest models.Product
		h.DB.Where("type = ?", pType).Order("id DESC").First(&latest)
		prefix := ProductKeyTypes[pType]
		if prefix == "" {
			prefix = pType
		}
		re := regexp.MustCompile(`\d+`)
		num := 1
		if latest.Name != nil {
			if m := re.FindString(*latest.Name); m != "" {
				if n, err := strconv.Atoi(m); err == nil {
					num = n + 1
				}
			}
		}
		skuName := fmt.Sprintf("%s%d", prefix, num)

		p := models.Product{
			Name:        strPtr(skuName),
			Type:        strPtr(pType),
			Price:       int64Ptr(price),
			Description: strPtr(desc),
			Status:      strPtr("AVAILABLE"),
		}

		if file, err := c.FormFile("banner"); err == nil && file != nil {
			if uploadedPath, err := h.Storage.Upload(file); err == nil && uploadedPath != "" {
				p.PathThumb = strPtr(uploadedPath)
				if scaledPath, sErr := h.Storage.CreateScaledThumbnailFromPath(uploadedPath); sErr == nil && scaledPath != "" {
					p.ImageThumbScale = strPtr(scaledPath)
				}
			}
		}

		h.DB.Create(&p)

		var measurementParts []string

		// Parse sizes[i][name] and sizes[i][value]
		for i := 0; i < 30; i++ {
			sName := c.PostForm(fmt.Sprintf("sizes[%d][name]", i))
			sValStr := c.PostForm(fmt.Sprintf("sizes[%d][value]", i))
			if sName != "" && sValStr != "" {
				val, err := strconv.ParseFloat(sValStr, 64)
				if err == nil {
					pID := p.ID
					h.DB.Create(&models.Size{
						ProductID: &pID,
						Name:      strPtr(sName),
						Value:     float64Ptr(val),
					})
					measurementParts = append(measurementParts, fmt.Sprintf("%s: %s", sName, sValStr))
				}
			}
		}

		// Also check legacy size_names[] and size_values[] if no sizes were found
		if len(measurementParts) == 0 {
			sizeNames := c.PostFormArray("size_names[]")
			sizeValues := c.PostFormArray("size_values[]")
			for i, name := range sizeNames {
				if i < len(sizeValues) && sizeValues[i] != "" {
					val, err := strconv.ParseFloat(sizeValues[i], 64)
					if err == nil && val > 0 {
						pID := p.ID
						h.DB.Create(&models.Size{
							ProductID: &pID,
							Name:      strPtr(name),
							Value:     float64Ptr(val),
						})
						measurementParts = append(measurementParts, fmt.Sprintf("%s: %s", name, sizeValues[i]))
					}
				}
			}
		}

		isAjax := c.GetHeader("X-Requested-With") == "XMLHttpRequest" || strings.Contains(c.GetHeader("Accept"), "application/json")
		if isAjax {
			c.JSON(http.StatusOK, gin.H{
				"success":      true,
				"product_code": *p.Name,
				"measurements": strings.Join(measurementParts, ", "),
			})
			return
		}

		c.Redirect(http.StatusFound, "/sale/product")
		return
	}

	type SizeItem struct {
		Index int
		Name  string
	}
	var sizesAo []SizeItem
	var sizesQuan []SizeItem
	for i, s := range SizeList {
		if i < 6 {
			sizesAo = append(sizesAo, SizeItem{Index: i, Name: s})
		} else {
			sizesQuan = append(sizesQuan, SizeItem{Index: i, Name: s})
		}
	}

	h.render(c, "product-create.html", pongo2.Context{
		"current_route":    "products",
		"product_types":    ProductTypes,
		"sizes_ao":         sizesAo,
		"sizes_quan":       sizesQuan,
		"size_inputs_col1": SizeList[:6],
		"size_inputs_col2": SizeList[6:],
	})
}

// UploadSessions renders the upload sessions view for V1
func (h *SaleV1Handler) UploadSessions(c *gin.Context) {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil || loc == nil {
		loc = time.FixedZone("Asia/Ho_Chi_Minh", 7*3600)
	}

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
	if len(sessionIDs) > 0 {
		h.DB.Table("product_upload_logs").
			Joins("JOIN products ON products.id = product_upload_logs.product_id").
			Where("product_upload_logs.session_id IN ?", sessionIDs).
			Select("product_upload_logs.session_id, products.type, products.status, count(*) as count").
			Group("product_upload_logs.session_id, products.type, products.status").
			Scan(&stats)
	}

	statsMap := make(map[string][]ProductStat)
	for _, st := range stats {
		statsMap[st.SessionID] = append(statsMap[st.SessionID], st)
	}

	type TypeCount struct {
		Type  string
		Count int
	}

	type V1SessionView struct {
		SessionID          string
		CreatedAtFormatted string
		WeekStr            string
		ShowWeekSeparator  bool
		TotalProducts      int
		SoldProducts       int
		TypeBreakdown      []TypeCount
	}

	var sessions []V1SessionView
	var lastWeek string

	for _, s := range rawSessions {
		tInLoc := s.CreatedAt.In(loc)
		year, week := tInLoc.ISOWeek()
		weekStr := fmt.Sprintf("%02d/%d", week, year)
		showSep := (weekStr != lastWeek)
		if showSep {
			lastWeek = weekStr
		}

		total := 0
		sold := 0
		typeCountMap := make(map[string]int)

		for _, st := range statsMap[s.SessionID] {
			total += st.Count
			if st.Status == "SOLD" {
				sold += st.Count
			}
			if st.Type != "" {
				typeCountMap[st.Type] += st.Count
			}
		}

		var typeBreakdown []TypeCount
		for _, pt := range ProductTypes {
			if cnt, ok := typeCountMap[pt]; ok && cnt > 0 {
				typeBreakdown = append(typeBreakdown, TypeCount{Type: pt, Count: cnt})
			}
		}
		for t, cnt := range typeCountMap {
			found := false
			for _, pt := range ProductTypes {
				if pt == t {
					found = true
					break
				}
			}
			if !found {
				typeBreakdown = append(typeBreakdown, TypeCount{Type: t, Count: cnt})
			}
		}

		sessions = append(sessions, V1SessionView{
			SessionID:          s.SessionID,
			CreatedAtFormatted: tInLoc.Format("02/01/2006 15:04"),
			WeekStr:            weekStr,
			ShowWeekSeparator:  showSep,
			TotalProducts:      total,
			SoldProducts:       sold,
			TypeBreakdown:      typeBreakdown,
		})
	}

	h.render(c, "upload-sessions.html", pongo2.Context{
		"current_route": "upload_sessions",
		"sessions":      sessions,
		"product_types": ProductTypes,
	})
}

// UploadSessionProducts returns products in a session as JSON
func (h *SaleV1Handler) UploadSessionProducts(c *gin.Context) {
	sessionID := c.Param("sessionId")
	if sessionID == "" {
		sessionID = c.Param("id")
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
			if logs[i].Product.PathThumb != nil && *logs[i].Product.PathThumb != "" {
				formatted := resolveImgURL(*logs[i].Product.PathThumb)
				logs[i].Product.PathThumb = &formatted
			}
			if logs[i].Product.ImageThumbScale != nil && *logs[i].Product.ImageThumbScale != "" {
				formatted := resolveImgURL(*logs[i].Product.ImageThumbScale)
				logs[i].Product.ImageThumbScaleURL = &formatted
			} else if logs[i].Product.PathThumb != nil && *logs[i].Product.PathThumb != "" {
				small := services.GridThumbURL(*logs[i].Product.PathThumb)
				logs[i].Product.ImageThumbScaleURL = &small
			}
			for j := range logs[i].Product.Images {
				logs[i].Product.Images[j].FilePath = resolveImgURL(logs[i].Product.Images[j].FilePath)
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{"logs": logs})
}

// 6. Product Delete
func (h *SaleV1Handler) ProductDelete(c *gin.Context) {
	id := c.Param("id")
	h.DB.Where("id = ?", id).Delete(&models.Product{})
	c.Redirect(http.StatusFound, "/sale/product")
}

// 7. Product Upload
func (h *SaleV1Handler) ProductUpload(c *gin.Context) {
	if c.Request.Method == "POST" {
		form, err := c.MultipartForm()
		if err == nil && form != nil {
			files := form.File["banner"]
			pType := c.PostForm("type")
			for _, file := range files {
				if uploadedPath, err := h.Storage.Upload(file); err == nil && uploadedPath != "" {
					cleanName := strings.ToUpper(strings.TrimSuffix(file.Filename, ".jpg"))
					cleanName = strings.TrimSuffix(cleanName, ".JPEG")
					cleanName = strings.TrimSuffix(cleanName, ".PNG")

					var prod models.Product
					if err := h.DB.Where("name = ? AND type = ?", cleanName, pType).First(&prod).Error; err == nil {
						prod.PathThumb = strPtr(uploadedPath)
						if scaledPath, sErr := h.Storage.CreateScaledThumbnailFromPath(uploadedPath); sErr == nil && scaledPath != "" {
							prod.ImageThumbScale = strPtr(scaledPath)
						}
						h.DB.Save(&prod)
					}
				}
			}
		}
		c.Redirect(http.StatusFound, "/sale/available-product")
		return
	}

	h.render(c, "product-upload.html", pongo2.Context{
		"current_route": "upload",
		"product_types": ProductTypes,
	})
}

// 8. Product Batch Upload
func (h *SaleV1Handler) ProductBatchUpload(c *gin.Context) {
	h.render(c, "product-batch-upload.html", pongo2.Context{
		"current_route": "upload",
		"product_types": ProductTypes,
	})
}

func (h *SaleV1Handler) ProductBatchUploadSingle(c *gin.Context) {
	file, err := c.FormFile("image")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Image required"})
		return
	}
	pType := c.PostForm("type")

	uploadedPath, err := h.Storage.Upload(file)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	baseName := strings.ToUpper(strings.TrimSuffix(file.Filename, ".jpg"))
	baseName = strings.TrimSuffix(baseName, ".jpeg")
	baseName = strings.TrimSuffix(baseName, ".png")

	var prod models.Product
	matched := false
	if err := h.DB.Where("name = ?", baseName).First(&prod).Error; err == nil {
		prod.PathThumb = strPtr(uploadedPath)
		if scaledPath, sErr := h.Storage.CreateScaledThumbnailFromPath(uploadedPath); sErr == nil && scaledPath != "" {
			prod.ImageThumbScale = strPtr(scaledPath)
		} else {
			prod.ImageThumbScale = strPtr(uploadedPath)
		}
		if pType != "" {
			prod.Type = strPtr(pType)
		}
		h.DB.Save(&prod)
		matched = true
	}

	fullURL := uploadedPath
	if !strings.HasPrefix(fullURL, "http://") && !strings.HasPrefix(fullURL, "https://") {
		fullURL = h.Storage.BaseURL + strings.TrimPrefix(uploadedPath, "storage/")
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"path":    uploadedPath,
		"url":     fullURL,
		"matched": matched,
		"product": baseName,
	})
}

// 9. Orders
func (h *SaleV1Handler) Orders(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	perPage := 20

	search := c.Query("search")
	status := c.Query("status")

	query := h.DB.Model(&models.Order{}).Preload("Products")

	if status != "" {
		query = query.Where("status IN ('NEW', 'ON HOLD', 'A SHIP NOW')").Order("status ASC, id DESC")
	} else {
		query = query.Order("id DESC")
	}

	if search != "" {
		sUpper := "%" + strings.ToUpper(search) + "%"
		query = query.Joins("LEFT JOIN order_products ON order_products.order_id = orders.id").
			Joins("LEFT JOIN products ON products.id = order_products.product_id").
			Where("UPPER(orders.name) LIKE ? OR orders.phone LIKE ? OR UPPER(orders.address) LIKE ? OR UPPER(products.name) LIKE ?", sUpper, "%"+search+"%", sUpper, sUpper)
	}

	var total int64
	query.Distinct("orders.id").Count(&total)

	offset := (page - 1) * perPage
	var orders []models.Order
	query.Distinct().Select("orders.*").Offset(offset).Limit(perPage).Find(&orders)

	var totalOrderNew int64
	var totalOrderNewPrice float64
	h.DB.Model(&models.Order{}).Where("status IN ('NEW', 'ON HOLD')").Count(&totalOrderNew)
	h.DB.Model(&models.Order{}).Where("status IN ('NEW', 'ON HOLD')").Select("COALESCE(SUM(COALESCE(final_amount, total_amount, 0)), 0)").Scan(&totalOrderNewPrice)

	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	now := time.Now().In(loc)
	startOfMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	endOfMonth := startOfMonth.AddDate(0, 1, 0).Add(-time.Second)

	var currentTotalOrder int64
	var currentTotalFinalPrice float64
	h.DB.Model(&models.Order{}).Where("created_at BETWEEN ? AND ?", startOfMonth, endOfMonth).Count(&currentTotalOrder)
	h.DB.Model(&models.Order{}).Where("created_at BETWEEN ? AND ?", startOfMonth, endOfMonth).Select("COALESCE(SUM(COALESCE(final_amount, total_amount, 0)), 0)").Scan(&currentTotalFinalPrice)

	type ProductItemView struct {
		ID           uint
		Name         string
		Type         string
		Price        int64
		DisplayThumb string
		PathThumb    string
	}

	type OrderItemView struct {
		ID                 uint
		Name               string
		Phone              string
		Address            string
		Note               string
		Desc               string
		Status             string
		CreatedAtFormatted string
		TotalAmount        int64
		FinalAmount        int64
		AdditionalAmount   int64
		FreeshipAmount     int64
		ShippingFee        int64
		DepositAmount      int64
		RemainingAmount    int64
		ViettelOrderAmount int64
		IsPaid             bool
		IsFreeship         bool
		Products           []ProductItemView
		CaptureJSON        string
	}

	var orderViews []OrderItemView
	for _, o := range orders {
		tot := int64Val(o.TotalAmount)
		dep := int64Val(o.DepositAmount)
		rem := tot - dep
		if o.IsPaid {
			rem = 0
		}
		if rem < 0 {
			rem = 0
		}

		var prodList []ProductItemView
		var captureProds []CaptureProductItem
		for _, p := range o.Products {
			prodList = append(prodList, ProductItemView{
				ID:           p.ID,
				Name:         strVal(p.Name),
				Type:         strVal(p.Type),
				Price:        int64Val(p.Price),
				DisplayThumb: getDisplayThumb(&p),
				PathThumb:    strVal(p.PathThumb),
			})
			captureProds = append(captureProds, CaptureProductItem{
				Name: strVal(p.Name),
				Path: resolveImgURL(getDisplayThumb(&p)),
			})
		}

		cTimeStr := ""
		if o.CreatedAt != nil {
			cTimeStr = FormatTimeAgo(o.CreatedAt)
		}

		payload := CaptureOrderPayload{
			ID:       o.ID,
			Name:     strVal(o.Name),
			Phone:    strVal(o.Phone),
			Address:  strVal(o.Address),
			Note:     strVal(o.Note),
			Total:    tot,
			Deposit:  dep,
			Final:    rem,
			IsPaid:   o.IsPaid,
			Products: captureProds,
		}
		captureBytes, _ := json.Marshal(payload)

		orderViews = append(orderViews, OrderItemView{
			ID:                 o.ID,
			Name:               strVal(o.Name),
			Phone:              strVal(o.Phone),
			Address:            strVal(o.Address),
			Note:               strVal(o.Note),
			Desc:               strVal(o.Desc),
			Status:             strVal(o.Status),
			CreatedAtFormatted: cTimeStr,
			TotalAmount:        tot,
			FinalAmount:        int64Val(o.FinalAmount),
			AdditionalAmount:   int64Val(o.AdditionalAmount),
			FreeshipAmount:     int64(float64Val(o.FreeshipAmount)),
			ShippingFee:        int64(float64Val(o.ShippingFee)),
			DepositAmount:      dep,
			RemainingAmount:    rem,
			ViettelOrderAmount: rem,
			IsPaid:             o.IsPaid,
			IsFreeship:         o.IsFreeship,
			Products:           prodList,
			CaptureJSON:        string(captureBytes),
		})
	}

	lastPage := int(math.Ceil(float64(total) / float64(perPage)))
	if lastPage < 1 {
		lastPage = 1
	}
	from := int64(offset + 1)
	if from > total {
		from = total
	}
	to := int64(offset + len(orders))

	h.render(c, "orders.html", pongo2.Context{
		"current_route":            "orders",
		"orders":                   orderViews,
		"search":                   search,
		"selected_status":          status,
		"total_order_new":          totalOrderNew,
		"total_order_new_price":    int64(totalOrderNewPrice),
		"current_total_order":      currentTotalOrder,
		"current_total_final_price": int64(currentTotalFinalPrice),
		"pagination": PaginationData{
			CurrentPage: page,
			PrevPage:    page - 1,
			NextPage:    page + 1,
			LastPage:    lastPage,
			PerPage:     perPage,
			Total:       total,
			From:        from,
			To:          to,
		},
	})
}

// 10. Summary Orders
func (h *SaleV1Handler) SummaryOrders(c *gin.Context) {
	search := c.Query("search")
	status := c.Query("status")

	query := h.DB.Model(&models.Order{}).Preload("Products")

	if status != "" {
		query = query.Where("status IN ('NEW', 'ON HOLD', 'A SHIP NOW')").Order("status ASC, id DESC")
	} else {
		query = query.Order("id DESC")
	}

	if search != "" {
		sUpper := "%" + strings.ToUpper(search) + "%"
		query = query.Joins("LEFT JOIN order_products ON order_products.order_id = orders.id").
			Joins("LEFT JOIN products ON products.id = order_products.product_id").
			Where("UPPER(orders.name) LIKE ? OR orders.phone LIKE ? OR UPPER(orders.address) LIKE ? OR UPPER(products.name) LIKE ?", sUpper, "%"+search+"%", sUpper, sUpper)
	}

	var orders []models.Order
	query.Distinct().Select("orders.*").Limit(100).Find(&orders)

	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		loc = time.FixedZone("UTC+7", 7*3600)
	}
	now := time.Now().In(loc)
	todayStr := now.Format("2006-01-02")
	yesterdayStr := now.AddDate(0, 0, -1).Format("2006-01-02")

	type StatResult struct {
		Count int64
		Total float64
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

	type ProductItemView struct {
		ID           uint
		Name         string
		DisplayThumb string
		PathThumb    string
	}

	type SummaryOrderView struct {
		ID                 uint
		ConsumerID         int
		Name               string
		Phone              string
		Address            string
		Note               string
		Desc               string
		Status             string
		CreatedAtFormatted string
		TotalAmount        int64
		FinalAmount        int64
		FreeshipAmount     int64
		ShippingFee        int64
		DepositAmount      int64
		RemainingAmount    int64
		ViettelOrderAmount int64
		IsPaid             bool
		IsFreeship         bool
		Products           []ProductItemView
		CaptureJSON        string
	}
	var orderViews []SummaryOrderView
	for _, o := range orders {
		tot := int64Val(o.TotalAmount)
		dep := int64Val(o.DepositAmount)
		rem := tot - dep
		if o.IsPaid {
			rem = 0
		}
		if rem < 0 {
			rem = 0
		}

		var prodList []ProductItemView
		var captureProds []CaptureProductItem
		for _, p := range o.Products {
			prodList = append(prodList, ProductItemView{
				ID:           p.ID,
				Name:         strVal(p.Name),
				DisplayThumb: getDisplayThumb(&p),
				PathThumb:    strVal(p.PathThumb),
			})
			captureProds = append(captureProds, CaptureProductItem{
				Name: strVal(p.Name),
				Path: resolveImgURL(getDisplayThumb(&p)),
			})
		}

		cTimeStr := ""
		if o.CreatedAt != nil {
			cTimeStr = FormatTimeAgo(o.CreatedAt)
		}

		consID := 0
		if o.ConsumerID != nil {
			consID = *o.ConsumerID
		}

		payload := CaptureOrderPayload{
			ID:       o.ID,
			Name:     strVal(o.Name),
			Phone:    strVal(o.Phone),
			Address:  strVal(o.Address),
			Note:     strVal(o.Note),
			Total:    tot,
			Deposit:  dep,
			Final:    rem,
			IsPaid:   o.IsPaid,
			Products: captureProds,
		}
		captureBytes, _ := json.Marshal(payload)

		orderViews = append(orderViews, SummaryOrderView{
			ID:                 o.ID,
			ConsumerID:         consID,
			Name:               strVal(o.Name),
			Phone:              strVal(o.Phone),
			Address:            strVal(o.Address),
			Note:               strVal(o.Note),
			Desc:               strVal(o.Desc),
			Status:             strVal(o.Status),
			CreatedAtFormatted: cTimeStr,
			TotalAmount:        tot,
			FinalAmount:        int64Val(o.FinalAmount),
			FreeshipAmount:     int64(float64Val(o.FreeshipAmount)),
			ShippingFee:        int64(float64Val(o.ShippingFee)),
			DepositAmount:      dep,
			RemainingAmount:    rem,
			ViettelOrderAmount: rem,
			IsPaid:             o.IsPaid,
			IsFreeship:         o.IsFreeship,
			Products:           prodList,
			CaptureJSON:        string(captureBytes),
		})
	}

	h.render(c, "orders-summary.html", pongo2.Context{
		"current_route":              "summary",
		"orders":                     orderViews,
		"search":                     search,
		"total_sold_today":           todayStat.Count,
		"total_sold_today_price":     int64(todayStat.Total),
		"total_sold_yesterday":       yesterdayStat.Count,
		"total_sold_yesterday_price": int64(yesterdayStat.Total),
		"current_total_order":        currentTotalOrder,
		"current_total_final_price":  int64(currentTotalFinalPrice),
	})
}

// 11. Order Detail & Update
func (h *SaleV1Handler) OrderDetail(c *gin.Context) {
	id := c.Param("id")

	if c.Request.Method == "POST" {
		var o models.Order
		if err := h.DB.First(&o, id).Error; err != nil {
			c.String(http.StatusNotFound, "Order not found")
			return
		}

		o.Name = strPtr(c.PostForm("name"))
		o.Phone = strPtr(strings.ReplaceAll(c.PostForm("phone"), " ", ""))
		o.Address = strPtr(c.PostForm("address"))
		o.Note = strPtr(c.PostForm("note"))
		o.Desc = strPtr(c.PostForm("desc"))
		o.Status = strPtr(c.PostForm("status"))
		o.IsPaid = c.PostForm("is_paid") == "on"
		o.IsFreeship = c.PostForm("is_freeship") == "on"

		additionalAmount, _ := strconv.ParseInt(c.PostForm("additional_amount"), 10, 64)
		freeshipAmount, _ := strconv.ParseFloat(c.PostForm("freeship_amount"), 64)
		shippingFee, errFee := strconv.ParseFloat(c.PostForm("shipping_fee"), 64)
		if o.IsFreeship {
			if errFee != nil || (shippingFee == 0 && c.PostForm("shipping_fee") == "") {
				shippingFee = 15000
			}
		} else {
			shippingFee = 0
		}
		depositAmount, _ := strconv.ParseInt(c.PostForm("deposit_amount"), 10, 64)
		o.AdditionalAmount = int64Ptr(additionalAmount)
		o.FreeshipAmount = float64Ptr(freeshipAmount)
		o.ShippingFee = float64Ptr(shippingFee)
		o.DepositAmount = int64Ptr(depositAmount)

		productIDs := c.PostFormArray("products[]")
		var products []models.Product
		if len(productIDs) > 0 {
			h.DB.Where("id IN ?", productIDs).Find(&products)
		}

		var itemsTotal int64
		for _, p := range products {
			itemsTotal += int64Val(p.Price)
		}
		totalAmount := itemsTotal + additionalAmount - int64(freeshipAmount)
		shipFee := int64(0)
		if o.IsFreeship && o.ShippingFee != nil {
			shipFee = int64(*o.ShippingFee)
		}
		finalAmount := totalAmount - shipFee
		if finalAmount < 0 {
			finalAmount = 0
		}
		o.TotalAmount = int64Ptr(totalAmount)
		o.FinalAmount = int64Ptr(finalAmount)

		h.DB.Save(&o)

		var existingOPs []models.OrderProduct
		h.DB.Where("order_id = ?", o.ID).Order("id ASC").Find(&existingOPs)
		newSet := make(map[uint]bool)
		for _, p := range products {
			newSet[p.ID] = true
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
			h.DB.Where("id IN ?", idsToDelete).Delete(&models.OrderProduct{})
		}
		for _, p := range products {
			if !keptProducts[p.ID] {
				oID := o.ID
				pID := p.ID
				h.DB.Create(&models.OrderProduct{
					OrderID:   &oID,
					ProductID: &pID,
				})
			}
		}
		h.updateProductStatuses()

		backRoute := c.PostForm("backRoute")
		if backRoute != "" {
			c.Redirect(http.StatusFound, backRoute)
			return
		}
		c.Redirect(http.StatusFound, "/sale/order/"+id)
		return
	}

	var order models.Order
	if err := h.DB.Preload("Products").First(&order, id).Error; err != nil {
		c.String(http.StatusNotFound, "Order not found")
		return
	}

	var orderProductIDs []uint
	for _, p := range order.Products {
		orderProductIDs = append(orderProductIDs, p.ID)
	}

	var availableProducts []models.Product
	availQuery := h.DB.Where("status = 'AVAILABLE'")
	if len(orderProductIDs) > 0 {
		availQuery = availQuery.Where("id NOT IN ?", orderProductIDs)
	}
	availQuery.Order("id DESC").Find(&availableProducts)

	type ProductItemView struct {
		ID           uint
		Name         string
		Type         string
		Price        int64
		DisplayThumb string
		PathThumb    string
	}

	var orderProds, availProds []ProductItemView
	for _, p := range order.Products {
		orderProds = append(orderProds, ProductItemView{
			ID:           p.ID,
			Name:         strVal(p.Name),
			Type:         strVal(p.Type),
			Price:        int64Val(p.Price),
			DisplayThumb: getDisplayThumb(&p),
			PathThumb:    strVal(p.PathThumb),
		})
	}
	for _, p := range availableProducts {
		availProds = append(availProds, ProductItemView{
			ID:           p.ID,
			Name:         strVal(p.Name),
			Type:         strVal(p.Type),
			Price:        int64Val(p.Price),
			DisplayThumb: getDisplayThumb(&p),
			PathThumb:    strVal(p.PathThumb),
		})
	}

	h.render(c, "order-detail.html", pongo2.Context{
		"current_route": "orders",
		"order": gin.H{
			"ID":               order.ID,
			"Name":             strVal(order.Name),
			"Phone":            strVal(order.Phone),
			"Address":          strVal(order.Address),
			"Note":             strVal(order.Note),
			"Desc":             strVal(order.Desc),
			"Status":           strVal(order.Status),
			"AdditionalAmount": int64Val(order.AdditionalAmount),
			"FreeshipAmount":   int64(float64Val(order.FreeshipAmount)),
			"ShippingFee":      int64(float64Val(order.ShippingFee)),
			"DepositAmount":    int64Val(order.DepositAmount),
			"IsPaid":           order.IsPaid,
			"IsFreeship":       order.IsFreeship,
			"Products":         orderProds,
		},
		"available_products": availProds,
		"back_route":         c.Request.Referer(),
	})
}

// 12. Order Create
func (h *SaleV1Handler) OrderCreate(c *gin.Context) {
	if c.Request.Method == "POST" {
		name := c.PostForm("name")
		phone := strings.ReplaceAll(c.PostForm("phone"), " ", "")
		address := c.PostForm("address")
		note := c.PostForm("note")
		desc := c.PostForm("desc")
		isPaid := c.PostForm("is_paid") == "on"
		isFreeship := c.PostForm("is_freeship") == "on"

		additionalAmount, _ := strconv.ParseInt(c.PostForm("additional_amount"), 10, 64)
		freeshipAmount, _ := strconv.ParseFloat(c.PostForm("freeship_amount"), 64)
		shippingFee, errFee := strconv.ParseFloat(c.PostForm("shipping_fee"), 64)
		if isFreeship {
			if errFee != nil || (shippingFee == 0 && c.PostForm("shipping_fee") == "") {
				shippingFee = 15000
			}
		} else {
			shippingFee = 0
		}
		depositAmount, _ := strconv.ParseInt(c.PostForm("deposit_amount"), 10, 64)

		productIDs := c.PostFormArray("products[]")
		var products []models.Product
		if len(productIDs) > 0 {
			h.DB.Where("id IN ?", productIDs).Find(&products)
		}

		var itemsTotal int64
		for _, p := range products {
			itemsTotal += int64Val(p.Price)
		}
		totalAmount := itemsTotal + additionalAmount - int64(freeshipAmount)
		if totalAmount < 0 {
			totalAmount = 0
		}
		finalAmount := totalAmount - int64(shippingFee)
		if finalAmount < 0 {
			finalAmount = 0
		}

		consumerIDStr := c.PostForm("consumer_id")
		consumerID, _ := strconv.Atoi(consumerIDStr)
		if consumerID == 0 && phone != "" {
			var cons models.Consumer
			if err := h.DB.Where("phone = ?", phone).First(&cons).Error; err != nil {
				cons = models.Consumer{Name: strPtr(name), Phone: strPtr(phone), Address: strPtr(address)}
				h.DB.Create(&cons)
			}
			consumerID = int(cons.ID)
		}

		order := models.Order{
			ConsumerID:       &consumerID,
			Name:             strPtr(name),
			Phone:            strPtr(phone),
			Address:          strPtr(address),
			Note:             strPtr(note),
			Desc:             strPtr(desc),
			Status:           strPtr("NEW"),
			TotalAmount:      int64Ptr(totalAmount),
			FinalAmount:      int64Ptr(finalAmount),
			AdditionalAmount: int64Ptr(additionalAmount),
			FreeshipAmount:   float64Ptr(freeshipAmount),
			ShippingFee:      float64Ptr(shippingFee),
			DepositAmount:    int64Ptr(depositAmount),
			IsPaid:           isPaid,
			IsFreeship:       isFreeship,
		}
		h.DB.Create(&order)

		for _, p := range products {
			oID := order.ID
			pID := p.ID
			h.DB.Create(&models.OrderProduct{
				OrderID:   &oID,
				ProductID: &pID,
			})
		}
		h.updateProductStatuses()

		c.Redirect(http.StatusFound, "/sale/order")
		return
	}

	var availableProducts []models.Product
	h.DB.Where("status = 'AVAILABLE'").Order("id DESC").Find(&availableProducts)

	var consumer models.Consumer
	if cID := c.Query("consumer_id"); cID != "" {
		h.DB.First(&consumer, cID)
	}

	type ProductItemView struct {
		ID           uint
		Name         string
		Type         string
		Price        int64
		DisplayThumb string
		PathThumb    string
	}
	var availProds []ProductItemView
	for _, p := range availableProducts {
		availProds = append(availProds, ProductItemView{
			ID:           p.ID,
			Name:         strVal(p.Name),
			Type:         strVal(p.Type),
			Price:        int64Val(p.Price),
			DisplayThumb: getDisplayThumb(&p),
			PathThumb:    strVal(p.PathThumb),
		})
	}

	h.render(c, "order-create.html", pongo2.Context{
		"current_route": "orders",
		"products":      availProds,
		"consumer": gin.H{
			"ID":      consumer.ID,
			"Name":    strVal(consumer.Name),
			"Phone":   strVal(consumer.Phone),
			"Address": strVal(consumer.Address),
		},
		"back_route": c.Request.Referer(),
	})
}

// 13. Order Delete
func (h *SaleV1Handler) OrderDelete(c *gin.Context) {
	id := c.Param("id")
	h.DB.Where("id = ?", id).Delete(&models.Order{})
	h.DB.Where("order_id = ?", id).Delete(&models.OrderProduct{})
	h.updateProductStatuses()
	c.Redirect(http.StatusFound, "/sale/order")
}

// 14. Order Complete
func (h *SaleV1Handler) OrderComplete(c *gin.Context) {
	id := c.Param("id")
	h.DB.Model(&models.Order{}).Where("id = ?", id).Update("status", "COMPLETED")
	referer := c.Request.Referer()
	if referer == "" {
		referer = "/sale/order-summary"
	}
	c.Redirect(http.StatusFound, referer)
}

// 15. Order Ship
func (h *SaleV1Handler) OrderShip(c *gin.Context) {
	id := c.Param("id")
	h.DB.Model(&models.Order{}).Where("id = ?", id).Update("status", "A SHIP NOW")
	referer := c.Request.Referer()
	if referer == "" {
		referer = "/sale/order-summary"
	}
	c.Redirect(http.StatusFound, referer)
}

// 15b. Order Hold
func (h *SaleV1Handler) OrderHold(c *gin.Context) {
	id := c.Param("id")
	h.DB.Model(&models.Order{}).Where("id = ?", id).Update("status", "ON HOLD")
	referer := c.Request.Referer()
	if referer == "" {
		referer = "/sale/order-summary"
	}
	c.Redirect(http.StatusFound, referer)
}

// 16. Smart Order Create
func (h *SaleV1Handler) SmartOrderCreate(c *gin.Context) {
	if c.Request.Method == "POST" {
		text := c.PostForm("description")
		if strings.TrimSpace(text) == "" {
			c.Redirect(http.StatusFound, "/sale/smart-order-create")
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
		seenProductIDs := make(map[uint]bool)

		for _, code := range parsed.Products {
			code = strings.TrimSpace(code)
			if code == "" {
				continue
			}
			var prod models.Product
			if err := h.DB.Where("LOWER(name) LIKE ? AND status = 'AVAILABLE'", "%"+strings.ToLower(code)+"%").
				Order("id DESC").
				First(&prod).Error; err == nil {
				if !seenProductIDs[prod.ID] {
					seenProductIDs[prod.ID] = true
					matchedProducts = append(matchedProducts, prod)
					cleanProductIDs = append(cleanProductIDs, prod.ID)
				}
			}
		}

		var itemsTotal int64
		for _, p := range matchedProducts {
			itemsTotal += int64Val(p.Price)
		}

		// Consumer handling
		var consumerID *int
		cleanPhone := parsed.Phone
		if cleanPhone != "" {
			var cons models.Consumer
			if err := h.DB.Where("phone = ?", cleanPhone).First(&cons).Error; err != nil {
				cons = models.Consumer{
					Name:    strPtr(parsed.Name),
					Phone:   strPtr(cleanPhone),
					Address: strPtr(parsed.Address),
				}
				if err := h.DB.Create(&cons).Error; err == nil {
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
					h.DB.Model(&cons).Updates(updates)
				}
			}
		}

		status := "NEW"
		order := models.Order{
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

		if err := h.DB.Create(&order).Error; err != nil {
			c.Redirect(http.StatusFound, "/sale/smart-order-create")
			return
		}

		for _, pID := range cleanProductIDs {
			prodID := pID
			oID := order.ID
			h.DB.Create(&models.OrderProduct{
				OrderID:   &oID,
				ProductID: &prodID,
			})
		}

		if len(cleanProductIDs) > 0 {
			h.DB.Model(&models.Product{}).Where("id IN ?", cleanProductIDs).Update("status", "SOLD")
		}
		h.updateProductStatuses()

		if h.FB != nil {
			for _, pID := range cleanProductIDs {
				h.FB.Dispatch(pID, services.FBActionSold)
			}
		}

		c.Redirect(http.StatusFound, fmt.Sprintf("/sale/order/%d", order.ID))
		return
	}

	h.render(c, "smart-order-create.html", pongo2.Context{
		"current_route": "orders",
	})
}

// 17. Consumers
func (h *SaleV1Handler) Consumers(c *gin.Context) {
	type ConsumerView struct {
		ID          uint   `gorm:"column:id"`
		Name        string `gorm:"column:name"`
		Phone       string `gorm:"column:phone"`
		Address     string `gorm:"column:address"`
		OrdersCount int64  `gorm:"column:orders_count"`
	}
	var consumerViews []ConsumerView

	h.DB.Table("consumers").
		Select("consumers.id, COALESCE(consumers.name, '') as name, COALESCE(consumers.phone, '') as phone, COALESCE(consumers.address, '') as address, COUNT(orders.id) as orders_count").
		Joins("LEFT JOIN orders ON orders.consumer_id = consumers.id OR (orders.phone = consumers.phone AND consumers.phone != '')").
		Group("consumers.id, consumers.name, consumers.phone, consumers.address").
		Order("consumers.id DESC").
		Limit(100).
		Scan(&consumerViews)

	h.render(c, "consumers.html", pongo2.Context{
		"current_route": "consumers",
		"consumers":     consumerViews,
	})
}

func (h *SaleV1Handler) updateProductStatuses() {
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

func formatProductSizes(p *models.Product) string {
	var parts []string
	var duLaiVal float64
	hasDuLai := false

	for _, s := range p.Sizes {
		if s.Name != nil && *s.Name == "DƯ LAI" && s.Value != nil {
			duLaiVal = *s.Value
			hasDuLai = true
			break
		}
	}

	for _, s := range p.Sizes {
		if s.Name == nil || s.Value == nil || *s.Name == "DƯ LAI" {
			continue
		}
		sName := *s.Name
		prefix := MappingSizes[sName]
		if prefix == "" {
			prefix = sName
		}
		val := *s.Value
		if sName == "EO QUẦN" {
			val = *s.Value * 2
		}
		part := fmt.Sprintf("%s%g", prefix, val)
		if sName == "DÀI QUẦN" && hasDuLai && duLaiVal > 0 {
			part += fmt.Sprintf(" (+%g)", duLaiVal)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " - ")
}

func FormatTimeAgo(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	now := time.Now()
	diff := now.Sub(*t)
	if diff < 0 {
		return "just now"
	}

	seconds := int(diff.Seconds())
	minutes := int(diff.Minutes())
	hours := int(diff.Hours())
	days := hours / 24

	if seconds < 60 {
		return "just now"
	} else if minutes == 1 {
		return "1 min ago"
	} else if minutes < 60 {
		return fmt.Sprintf("%d mins ago", minutes)
	} else if hours == 1 {
		return "1 hour ago"
	} else if hours < 24 {
		return fmt.Sprintf("%d hours ago", hours)
	} else if days == 1 {
		return "1 day ago"
	} else if days < 30 {
		return fmt.Sprintf("%d days ago", days)
	} else if days < 60 {
		return "1 month ago"
	} else if days < 365 {
		return fmt.Sprintf("%d months ago", days/30)
	} else {
		years := days / 365
		if years == 1 {
			return "1 year ago"
		}
		return fmt.Sprintf("%d years ago", years)
	}
}
