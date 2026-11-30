// usage_check prints how much of each external service's free tier the shop uses.
// The checks themselves live in services/usagecheck (shared with the portal page).
//
// Only RENDER_API_KEY (+ optional RENDER_SERVICE_ID, CRONJOB_API_KEY) must be set locally
// (e.g. in the gitignored .env); Cloudinary credentials and DATABASE_DSN are read from the
// Render service's environment so they never need to be copied around.
//
//	go run ./cmd/usage_check          # human-readable report
//	go run ./cmd/usage_check -json    # machine-readable
package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"sale-app/services/usagecheck"

	_ "github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"
)

func main() {
	asJSON := flag.Bool("json", false, "print JSON instead of a table")
	flag.Parse()
	_ = godotenv.Load()

	cfg := usagecheck.Config{
		RenderAPIKey:    os.Getenv("RENDER_API_KEY"),
		RenderServiceID: os.Getenv("RENDER_SERVICE_ID"),
		CronJobAPIKey:   os.Getenv("CRONJOB_API_KEY"),
	}
	if cfg.RenderAPIKey == "" {
		fmt.Fprintln(os.Stderr, "RENDER_API_KEY is not set (add it to the local .env)")
		os.Exit(2)
	}
	env, err := usagecheck.RenderEnv(cfg.RenderAPIKey, cfg.RenderServiceID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "read Render env vars:", err)
	}
	cfg.CloudinaryName = env["CLOUDINARY_CLOUD_NAME"]
	cfg.CloudinaryKey = env["CLOUDINARY_API_KEY"]
	cfg.CloudinarySecret = env["CLOUDINARY_API_SECRET"]
	if dsn := env["DATABASE_DSN"]; dsn != "" {
		if db, err := sql.Open("mysql", dsn); err == nil {
			defer db.Close()
			cfg.DB = db
		}
	}

	report := usagecheck.Run(cfg)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
		return
	}
	fmt.Print(usagecheck.FormatTable(report))
}
