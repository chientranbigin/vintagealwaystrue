package main

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"

	"sale-app/config"
	"sale-app/handlers"
	"sale-app/models"
	"sale-app/services"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() {
	cfg := config.LoadConfig()

	fmt.Println("Connecting to TiDB Cloud MySQL database...")
	db, err := gorm.Open(mysql.Open(cfg.DatabaseDSN), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}

	sqlDB, err := db.DB()
	if err == nil {
		sqlDB.SetMaxIdleConns(10)
		sqlDB.SetMaxOpenConns(50)
	}
	db.Exec("SET time_zone = '+07:00'")
	db.Exec("ALTER TABLE orders ADD COLUMN IF NOT EXISTS shipping_fee DOUBLE DEFAULT 0")
	db.Exec("ALTER TABLE categories ADD COLUMN IF NOT EXISTS needs_album_reorder BOOLEAN DEFAULT FALSE")
	db.Exec("ALTER TABLE products ADD COLUMN IF NOT EXISTS fb_album_app INT DEFAULT 1")
	if err := db.AutoMigrate(&models.AlbumResyncJob{}, &models.CopilotConversation{}, &models.CopilotMessageRecord{}); err != nil {
		log.Printf("Warning: AutoMigrate AlbumResyncJob error: %v\n", err)
	}
	services.InitUsageTracking(db)
	fmt.Println("Connected to TiDB Cloud successfully (time_zone = +07:00)!")

	r := gin.Default()

	// Native CORS middleware
	r.Use(func(c *gin.Context) {
		c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, accept, origin, Cache-Control, X-Requested-With, X-Copilot-Secret")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS, GET, PUT, DELETE")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	})

	// Auth Handler & Middleware
	auth := handlers.NewAuthHandler(db, cfg)
	r.Use(auth.AuthMiddleware())

	// Health check for Render
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "engine": "golang"})
	})

	// Login & Logout routes
	r.GET("/login", func(c *gin.Context) {
		c.File("./static/login.html")
	})
	r.POST("/api/login", auth.Login)
	r.GET("/logout", auth.Logout)

	// Serve Static assets
	r.Static("/js", "./public/js")
	r.Static("/css", "./public/css")
	r.Static("/images", "./public/images")
	r.Static("/admin-theme", "./public/admin-theme")
	r.Static("/customer-theme", "./public/customer-theme")

	// Storage proxy / file server
	r.GET("/storage/*filepath", func(c *gin.Context) {
		subPath := c.Param("filepath")
		localPath := "./storage" + subPath
		if _, err := os.Stat(localPath); err == nil {
			c.File(localPath)
			return
		}
		// If not found locally, redirect to public CDN
		mediaBase := cfg.MediaBaseURL
		if !strings.HasSuffix(mediaBase, "/") {
			mediaBase += "/"
		}
		c.Redirect(http.StatusMovedPermanently, services.DeliveryURL(mediaBase+strings.TrimPrefix(subPath, "/")))
	})

	// ==========================================
	// Sale V1 Handlers (Server-rendered Blade UI)
	// ==========================================
	v1 := handlers.NewSaleV1Handler(db, cfg)
	sale := r.Group("/sale")
	{
		sale.GET("", v1.Home)
		sale.GET("/", v1.Home)

		sale.GET("/product", v1.Products)
		sale.POST("/product", func(c *gin.Context) {
			values := url.Values{}
			for _, key := range []string{"search", "type", "status", "from_search_key", "from_search_value", "to_search_value", "sold_from", "sold_to"} {
				if val := strings.TrimSpace(c.PostForm(key)); val != "" {
					values.Set(key, val)
				}
			}
			redirectURL := "/sale/product"
			if qs := values.Encode(); qs != "" {
				redirectURL += "?" + qs
			}
			c.Redirect(http.StatusFound, redirectURL)
		})
		sale.GET("/available-product", v1.AvailableProducts)
		sale.POST("/available-product", func(c *gin.Context) {
			values := url.Values{}
			for _, key := range []string{"search", "type", "from_search_key", "from_search_value", "to_search_value", "from_search_key_2", "from_search_value_2", "to_search_value_2"} {
				if val := strings.TrimSpace(c.PostForm(key)); val != "" {
					values.Set(key, val)
				}
			}
			redirectURL := "/sale/available-product"
			if qs := values.Encode(); qs != "" {
				redirectURL += "?" + qs
			}
			c.Redirect(http.StatusFound, redirectURL)
		})
		sale.GET("/product/:id", v1.ProductDetail)
		sale.POST("/product/:id", v1.ProductDetail)
		sale.GET("/product/delete/:id", v1.ProductDelete)
		sale.GET("/product-create", v1.ProductCreate)
		sale.POST("/product-create", v1.ProductCreate)
		sale.GET("/product-upload", v1.ProductUpload)
		sale.POST("/product-upload", v1.ProductUpload)
		sale.GET("/product-batch-upload", v1.ProductBatchUpload)
		sale.POST("/product-batch-upload/single", v1.ProductBatchUploadSingle)

		sale.GET("/order", v1.Orders)
		sale.POST("/order", func(c *gin.Context) {
			c.Redirect(http.StatusFound, "/sale/order")
		})
		sale.GET("/order-summary", v1.SummaryOrders)
		sale.GET("/order/:id", v1.OrderDetail)
		sale.POST("/order/:id", v1.OrderDetail)
		sale.GET("/order/delete/:id", v1.OrderDelete)
		sale.GET("/order-create", v1.OrderCreate)
		sale.POST("/order-create", v1.OrderCreate)
		sale.GET("/smart-order-create", v1.SmartOrderCreate)
		sale.POST("/smart-order-create", v1.SmartOrderCreate)
		sale.GET("/complete/:id", v1.OrderComplete)
		sale.GET("/ship/:id", v1.OrderShip)
		sale.GET("/hold/:id", v1.OrderHold)
		sale.GET("/consumer", v1.Consumers)
		sale.GET("/upload-sessions", v1.UploadSessions)
		sale.GET("/upload-sessions/:sessionId/products", v1.UploadSessionProducts)
	}

	// ==========================================
	// Sale V2 API Handler (REST API for Vue SPA)
	// ==========================================
	v2 := handlers.NewSaleV2Handler(db, cfg)
	v2.FB = v1.FB // Share singleton FacebookService across V1 & V2 handlers
	api := r.Group("/salev2/api")
	{
		api.GET("/products", v2.Products)
		api.GET("/product/:id", v2.ProductDetail)
		api.POST("/product/store", v2.StoreProduct)
		api.POST("/product/:id/update", v2.UpdateProduct)
		api.DELETE("/product/:id", v2.DestroyProduct)

		api.GET("/orders", v2.Orders)
		api.GET("/order/:id", v2.OrderDetail)
		api.POST("/api/order", v2.StoreOrder)
		api.POST("/order", v2.StoreOrder)
		api.POST("/order/smart-create", v2.SmartOrderCreate)
		api.POST("/smart-order-create", v2.SmartOrderCreate)
		api.POST("/order/smart-parse", v2.SmartOrderParse)
		api.POST("/order/:id", v2.UpdateOrder)
		api.POST("/order/:id/update", v2.UpdateOrder)
		api.POST("/order/:id/delete", v2.DestroyOrder)
		api.DELETE("/order/:id", v2.DestroyOrder)

		api.GET("/consumers", v2.Consumers)
		api.GET("/consumer/:id", v2.ConsumerDetail)
		api.GET("/customer-history/:phone", v2.CustomerHistory)

		api.GET("/dashboard-stats", v2.DashboardStats)
		api.GET("/service-usage", v2.ServiceUsage)
		api.GET("/orders-stats", v2.OrderStats)
		api.GET("/orders/stats", v2.OrderStats)
		api.GET("/upload-sessions", v2.UploadSessions)
		api.GET("/upload-sessions/:id/products", v2.UploadSessionProducts)
		api.GET("/products-by-upload", v2.ProductsByLatestUpload)
		api.GET("/sold-by-date", v2.SoldByDate)
		api.GET("/sold-by-date/:date/products", v2.SoldByDateProducts)
		api.GET("/upload-logs", v2.UploadLogs)
		api.POST("/upload-smart-group", v2.UploadSmartGroup)
		api.GET("/cloudinary/sign", v2.CloudinarySign)
		api.GET("/images/cleanup", v2.CleanupImages)
		api.POST("/images/cleanup", v2.CleanupImages)

		// Expense Routes
		api.GET("/expenses", v2.Expenses)
		api.POST("/expenses", v2.StoreExpense)
		api.DELETE("/expenses/:id", v2.DestroyExpense)

		// Category & Facebook Album Routes
		api.GET("/categories", v2.Categories)
		api.POST("/categories", v2.StoreCategory)
		api.PUT("/categories/:id", v2.UpdateCategory)
		api.GET("/facebook/albums", v2.FacebookAlbums)
		api.POST("/facebook/albums/create", v2.CreateFacebookAlbum)
		api.POST("/facebook/sync-album/:id", v2.ManualSyncProductAlbum)
		api.POST("/facebook/albums/resync", v2.ResyncCategoryAlbum)
		api.GET("/facebook/albums/resync-status", v2.AlbumResyncStatus)
		api.POST("/facebook/albums/resync/:id/cancel", v2.CancelAlbumResync)
		api.POST("/facebook/albums/resync/:id/resume", v2.ResumeAlbumResync)
		api.POST("/facebook/albums/resync/:id/skip-delete", v2.SkipDeleteAlbumResync)

		// Facebook Main Page Post & AI Content Routes
		api.GET("/facebook/post-init", v2.FacebookPostInit)
		api.GET("/facebook/category-products", v2.FacebookCategoryProducts)
		api.POST("/facebook/generate-content", v2.FacebookGenerateContent)
		api.POST("/facebook/publish-main-post", v2.FacebookPublishMainPost)

		// Facebook Ads Manager Routes
		api.GET("/fb-ads/overview", v2.FBAdsOverview)
		api.GET("/fb-ads/posts", v2.FBAdsPosts)
		api.POST("/fb-ads/campaigns", v2.FBAdsCreateCampaign)
		api.POST("/fb-ads/campaigns/:id/status", v2.FBAdsToggleCampaignStatus)
	}

	// Sales Copilot Routes (Facebook Webhook + Graph API Sync + Real-time SSE screen)
	copilot := handlers.NewCopilotHandler(db, cfg, v1.FB)
	r.GET("/privacy-policy", copilot.PrivacyPolicy)
	r.GET("/data-deletion", copilot.DataDeletion)
	r.POST("/data-deletion", copilot.DataDeletion)
	r.GET("/terms", copilot.TermsOfService)
	r.GET("/webhook/facebook", copilot.VerifyWebhook)
	r.POST("/webhook/facebook", copilot.ReceiveWebhook)
	r.POST("/api/copilot/ingest", copilot.Ingest)
	api.GET("/copilot/sessions", copilot.ListSessions)
	api.GET("/copilot/stream", copilot.Stream)
	api.POST("/copilot/order", copilot.CreateOrderFromSession)
	api.POST("/copilot/sync-fb", copilot.SyncFBConversations)
	api.POST("/copilot/send-receipt", copilot.SendReceipt)
	api.POST("/copilot/send-text", copilot.SendText)
	api.POST("/copilot/reanalyze", copilot.Reanalyze)
	api.POST("/copilot/refresh", copilot.Refresh)
	api.POST("/copilot/send-product-images", copilot.SendProductImages)
	api.POST("/copilot/link-order", copilot.LinkOrder)
	api.GET("/usage", copilot.Usage)

	// Direct endpoint for external cron jobs (e.g. cron-job.org)
	r.GET("/api/images/cleanup", v2.CleanupImages)
	r.POST("/api/images/cleanup", v2.CleanupImages)

	// Serve SaleV2 Vue SPA
	r.GET("/salev2", func(c *gin.Context) {
		c.File("./static/salev2/index.html")
	})

	// SPA fallback for all frontend routes
	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/salev2/api") || strings.HasPrefix(path, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{"error": "API route not found"})
			return
		}
		if strings.HasPrefix(path, "/salev2") {
			c.File("./static/salev2/index.html")
			return
		}
		if path == "/sale" || strings.HasPrefix(path, "/sale/") {
			c.Redirect(http.StatusFound, "/sale")
			return
		}
		c.File("./static/salev2/index.html")
	})

	// Redirect root to /salev2
	r.GET("/", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/salev2")
	})

	fmt.Printf("Sale Golang server running on port :%s...\n", cfg.Port)
	if err := r.Run(":" + cfg.Port); err != nil {
		log.Fatalf("Server failed to run: %v", err)
	}
}
