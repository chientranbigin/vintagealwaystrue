package config

import (
	"os"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	Port            string
	DatabaseDSN     string
	MediaBaseURL    string
	FBPageID        string
	FBPageToken     string
	FBMainPageID     string
	FBMainPageToken  string
	FBMainPageToken2 string
	FBAdsToken       string
	FBAdAccountID    string
}

func LoadConfig() *Config {
	_ = godotenv.Load()

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	dsn := os.Getenv("DATABASE_DSN")
	if dsn == "" {
		// Default to TiDB Cloud Serverless credentials
		dsn = "24jHtiebmCYdexH.root:SaleDbPassword@2026@tcp(gateway01.ap-southeast-1.prod.aws.tidbcloud.com:4000)/sale_db?tls=true&charset=utf8mb4&parseTime=True&loc=Asia%2FHo_Chi_Minh&time_zone=%27%2B07%3A00%27"
	} else {
		if !strings.Contains(dsn, "time_zone=") {
			dsn += "&time_zone=%27%2B07%3A00%27"
		}
		if strings.Contains(dsn, "loc=Local") {
			dsn = strings.Replace(dsn, "loc=Local", "loc=Asia%2FHo_Chi_Minh", 1)
		} else if !strings.Contains(dsn, "loc=") {
			dsn += "&loc=Asia%2FHo_Chi_Minh"
		}
	}

	mediaBase := os.Getenv("MEDIA_BASE_URL")
	if mediaBase == "" {
		// Cloudinary CDN endpoint for sale storage
		mediaBase = "https://res.cloudinary.com/leq5n17r/image/upload/"
	}

	fbPageID := os.Getenv("FB_PAGE_ID")
	fbPageToken := os.Getenv("FB_PAGE_TOKEN")
	fbMainPageID := os.Getenv("FB_MAIN_PAGE_ID")
	fbMainPageToken := os.Getenv("FB_MAIN_PAGE_TOKEN")
	fbMainPageToken2 := os.Getenv("FB_MAIN_PAGE_TOKEN_2")
	fbAdsToken := os.Getenv("FB_ADS_TOKEN")
	fbAdAccountID := os.Getenv("FB_AD_ACCOUNT_ID")
	if fbAdAccountID == "" {
		fbAdAccountID = "act_274001369887577"
	}

	return &Config{
		Port:             port,
		DatabaseDSN:      dsn,
		MediaBaseURL:     mediaBase,
		FBPageID:         fbPageID,
		FBPageToken:      fbPageToken,
		FBMainPageID:     fbMainPageID,
		FBMainPageToken:  fbMainPageToken,
		FBMainPageToken2: fbMainPageToken2,
		FBAdsToken:       fbAdsToken,
		FBAdAccountID:    fbAdAccountID,
	}
}
