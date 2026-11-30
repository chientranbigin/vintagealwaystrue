package handlers

import (
	"net/http"
	"os"
	"sync"
	"time"

	"sale-app/services/usagecheck"

	"github.com/gin-gonic/gin"
)

// The usage report calls several provider APIs (cron-job.org allows only 100 calls/day on the
// free plan), so it is cached and only rebuilt on an explicit refresh or after the TTL.
const serviceUsageTTL = 10 * time.Minute

var (
	serviceUsageMu     sync.Mutex
	serviceUsageCache  *usagecheck.Report
	serviceUsageCached time.Time
)

// ServiceUsage returns free-tier usage of the external services (GET /salev2/api/service-usage[?refresh=1]).
func (h *SaleV2Handler) ServiceUsage(c *gin.Context) {
	serviceUsageMu.Lock()
	defer serviceUsageMu.Unlock()

	age := time.Since(serviceUsageCached)
	fresh := serviceUsageCache != nil && age < serviceUsageTTL
	if c.Query("refresh") == "1" && age >= time.Minute { // manual refresh, at most once a minute
		fresh = false
	}
	if !fresh {
		cfg := usagecheck.Config{
			RenderAPIKey:     os.Getenv("RENDER_API_KEY"),
			RenderServiceID:  os.Getenv("RENDER_SERVICE_ID"),
			CronJobAPIKey:    os.Getenv("CRONJOB_API_KEY"),
			CloudinaryName:   os.Getenv("CLOUDINARY_CLOUD_NAME"),
			CloudinaryKey:    os.Getenv("CLOUDINARY_API_KEY"),
			CloudinarySecret: os.Getenv("CLOUDINARY_API_SECRET"),
		}
		if h.DB != nil {
			if sqlDB, err := h.DB.DB(); err == nil {
				cfg.DB = sqlDB
			}
		}
		r := usagecheck.Run(cfg)
		serviceUsageCache = &r
		serviceUsageCached = time.Now()
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "cached_at": serviceUsageCached, "report": serviceUsageCache})
}
