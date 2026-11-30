// Package usagecheck reports how much of each external service's free tier the shop uses
// (Cloudinary, Render, TiDB Cloud, Google Vision, OpenAI, cron-job.org) and flags anything
// close to or over the free limit. Used by cmd/usage_check and the portal's service-usage page.
//
// Free-tier limits are in limits.json (looked up on the providers' sites, with sources and a
// verified_at date); the service-usage skill keeps it up to date.
package usagecheck

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed limits.json
var limitsJSON []byte

// Config holds the credentials a run needs. Empty values skip (or error) that service.
type Config struct {
	RenderAPIKey     string
	RenderServiceID  string
	CronJobAPIKey    string
	CloudinaryName   string
	CloudinaryKey    string
	CloudinarySecret string
	DB               *sql.DB
}

// Report is the result of one run.
type Report struct {
	CheckedAt        time.Time `json:"checked_at"`
	LimitsVerifiedAt string    `json:"limits_verified_at"`
	Checks           []Check   `json:"checks"`
	Summary          string    `json:"summary"`
	Alerts           int       `json:"alerts"` // number of WARN/OVER/ERROR checks
}

var runMu sync.Mutex

// Run checks every service. Runs are serialized because the checkers share package state.
func Run(cfg Config) Report {
	runMu.Lock()
	defer runMu.Unlock()
	checks = nil
	now = time.Now()
	monthOf = now.Format("2006-01")
	if err := loadLimits(); err != nil {
		fail("limits", err)
	}
	if cfg.RenderServiceID == "" {
		cfg.RenderServiceID = "srv-dbbmmu7avr4c7384dcd0"
	}
	if cfg.RenderAPIKey == "" {
		fail("Render", fmt.Errorf("RENDER_API_KEY is not set"))
	} else {
		auth := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+cfg.RenderAPIKey) }
		checkRender(cfg.RenderServiceID, auth)
	}
	checkCloudinary(map[string]string{
		"CLOUDINARY_CLOUD_NAME": cfg.CloudinaryName, "CLOUDINARY_API_KEY": cfg.CloudinaryKey, "CLOUDINARY_API_SECRET": cfg.CloudinarySecret,
	})
	checkDatabase(cfg.DB)
	checkCronJobs(cfg.CronJobAPIKey)

	r := Report{CheckedAt: now, LimitsVerifiedAt: lim.VerifiedAt, Checks: checks}
	var bad []string
	for _, c := range checks {
		if c.Status == "OVER" || c.Status == "WARN" || c.Status == "ERROR" {
			bad = append(bad, fmt.Sprintf("%s %s: %s", c.Status, c.Service, strings.TrimSpace(c.Metric)))
		}
	}
	r.Alerts = len(bad)
	if len(bad) == 0 {
		r.Summary = "all services within free limits"
	} else {
		r.Summary = strings.Join(bad, " | ")
	}
	return r
}

// RenderEnv reads the env vars of a Render service (used by the CLI to pick up credentials).
func RenderEnv(apiKey, serviceID string) (map[string]string, error) {
	if serviceID == "" {
		serviceID = "srv-dbbmmu7avr4c7384dcd0"
	}
	return renderEnv(serviceID, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+apiKey) })
}

type Limits struct {
	VerifiedAt string  `json:"verified_at"`
	WarnRatio  float64 `json:"warn_ratio"`
	Cloudinary struct {
		FreeCredits float64 `json:"free_credits"`
	} `json:"cloudinary"`
	Render struct {
		FreeInstanceHours float64 `json:"free_instance_hours"`
		FreeBandwidthGB   float64 `json:"free_bandwidth_gb"`
		FreeBuildMinutes  float64 `json:"free_build_minutes"`
	} `json:"render"`
	TiDB struct {
		FreeRowStorageGB float64 `json:"free_row_storage_gb"`
	} `json:"tidb"`
	GoogleVision struct {
		FreeUnits  float64 `json:"free_units"`
		USDPer1000 float64 `json:"usd_per_1000_after_free"`
	} `json:"google_vision"`
	OpenAI struct {
		MonthlyBudgetUSD float64 `json:"monthly_budget_usd"`
	} `json:"openai"`
}

var lim Limits

func loadLimits() error {
	if err := json.Unmarshal(limitsJSON, &lim); err != nil {
		return fmt.Errorf("limits.json: %w", err)
	}
	if lim.WarnRatio <= 0 {
		lim.WarnRatio = 0.8
	}
	return nil
}

type Check struct {
	Service string  `json:"service"`
	Metric  string  `json:"metric"`
	Used    float64 `json:"used"`
	Limit   float64 `json:"limit"`
	Unit    string  `json:"unit"`
	Status  string  `json:"status"` // OK, WARN, OVER, ERROR, INFO
	Note    string  `json:"note,omitempty"`
}

var (
	client  = &http.Client{Timeout: 30 * time.Second}
	checks  []Check
	now     = time.Now()
	monthOf = now.Format("2006-01")
)

func add(service, metric string, used, limit float64, unit, note string) {
	st := "OK"
	switch {
	case limit <= 0:
		st = "INFO"
	case used >= limit:
		st = "OVER"
	case used >= limit*lim.WarnRatio:
		st = "WARN"
	}
	checks = append(checks, Check{service, metric, used, limit, unit, st, note})
}

func fail(service string, err error) {
	checks = append(checks, Check{Service: service, Metric: "-", Status: "ERROR", Note: err.Error()})
}

func getJSON(rawURL string, out any, setAuth func(*http.Request)) error {
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return err
	}
	if setAuth != nil {
		setAuth(req)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: HTTP %d %s", strings.SplitN(rawURL, "?", 2)[0], resp.StatusCode, truncate(string(body), 200))
	}
	return json.Unmarshal(body, out)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func renderEnv(serviceID string, auth func(*http.Request)) (map[string]string, error) {
	var rows []struct {
		EnvVar struct{ Key, Value string } `json:"envVar"`
	}
	if err := getJSON("https://api.render.com/v1/services/"+serviceID+"/env-vars?limit=100", &rows, auth); err != nil {
		return map[string]string{}, err
	}
	env := map[string]string{}
	for _, r := range rows {
		env[r.EnvVar.Key] = r.EnvVar.Value
	}
	return env, nil
}

// ---------------- Render ----------------

func checkRender(serviceID string, auth func(*http.Request)) {
	const base = "https://api.render.com/v1"
	var svc struct {
		Suspended      string `json:"suspended"`
		ServiceDetails struct {
			Plan         string `json:"plan"`
			NumInstances int    `json:"numInstances"`
		} `json:"serviceDetails"`
	}
	if err := getJSON(base+"/services/"+serviceID, &svc, auth); err != nil {
		fail("Render", err)
		return
	}
	add("Render", "plan / suspended", 0, 0, "", fmt.Sprintf("plan=%s, suspended=%s", svc.ServiceDetails.Plan, svc.Suspended))

	// Bandwidth: calendar month so far (API allows at most one month per query).
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	var series []struct {
		Values []struct {
			Value float64 `json:"value"`
		} `json:"values"`
	}
	q := url.Values{"resource": {serviceID}, "startTime": {monthStart.Format(time.RFC3339)}, "resolutionSeconds": {"3600"}}
	if err := getJSON(base+"/metrics/bandwidth?"+q.Encode(), &series, auth); err != nil {
		fail("Render", err)
	} else {
		mb := 0.0
		for _, s := range series {
			for _, v := range s.Values {
				mb += v.Value
			}
		}
		add("Render", "bandwidth "+monthOf, mb/1024, lim.Render.FreeBandwidthGB, "GB", "")
	}

	// Build (pipeline) minutes this month, from deploy durations.
	mins, n, cursor := 0.0, 0, ""
	for page := 0; page < 10; page++ {
		var deps []struct {
			Cursor string `json:"cursor"`
			Deploy struct {
				CreatedAt  time.Time  `json:"createdAt"`
				FinishedAt *time.Time `json:"finishedAt"`
			} `json:"deploy"`
		}
		u := base + "/services/" + serviceID + "/deploys?limit=100"
		if cursor != "" {
			u += "&cursor=" + url.QueryEscape(cursor)
		}
		if err := getJSON(u, &deps, auth); err != nil {
			fail("Render", err)
			return
		}
		older := false
		for _, d := range deps {
			if d.Deploy.CreatedAt.Before(monthStart) {
				older = true
				continue
			}
			n++
			if d.Deploy.FinishedAt != nil {
				mins += d.Deploy.FinishedAt.Sub(d.Deploy.CreatedAt).Minutes()
			}
		}
		if older || len(deps) < 100 {
			break
		}
		cursor = deps[len(deps)-1].Cursor
	}
	add("Render", "build minutes "+monthOf, mins, lim.Render.FreeBuildMinutes, "min", fmt.Sprintf("%d deploys (estimate from deploy durations)", n))

	// Instance hours: a free service kept awake 24/7 uses every hour of the month.
	daysInMonth := float64(time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day())
	inst := svc.ServiceDetails.NumInstances
	if inst == 0 {
		inst = 1
	}
	add("Render", "instance hours (projected, 24/7)", daysInMonth*24*float64(inst), lim.Render.FreeInstanceHours, "h",
		"kept awake by cron-job.org; billing page is the source of truth")
}

// ---------------- Cloudinary ----------------

func checkCloudinary(env map[string]string) {
	name, key, secret := env["CLOUDINARY_CLOUD_NAME"], env["CLOUDINARY_API_KEY"], env["CLOUDINARY_API_SECRET"]
	if name == "" || key == "" || secret == "" {
		fail("Cloudinary", fmt.Errorf("credentials missing from Render env"))
		return
	}
	var u struct {
		Plan        string `json:"plan"`
		LastUpdated string `json:"last_updated"`
		Credits     struct {
			Usage float64 `json:"usage"`
			Limit float64 `json:"limit"`
		} `json:"credits"`
		Bandwidth struct {
			Usage   float64 `json:"usage"`
			Credits float64 `json:"credits_usage"`
		} `json:"bandwidth"`
		Storage struct {
			Usage   float64 `json:"usage"`
			Credits float64 `json:"credits_usage"`
		} `json:"storage"`
		Transformations struct {
			Usage   float64 `json:"usage"`
			Credits float64 `json:"credits_usage"`
		} `json:"transformations"`
		Resources int `json:"resources"`
	}
	auth := func(r *http.Request) { r.SetBasicAuth(key, secret) }
	if err := getJSON("https://api.cloudinary.com/v1_1/"+name+"/usage", &u, auth); err != nil {
		fail("Cloudinary", err)
		return
	}
	add("Cloudinary", "credits (rolling 30d) vs FREE", u.Credits.Usage, lim.Cloudinary.FreeCredits, "credits",
		fmt.Sprintf("plan=%s, plan limit=%.0f, updated %s", u.Plan, u.Credits.Limit, u.LastUpdated))
	add("Cloudinary", "  bandwidth", u.Bandwidth.Credits, 0, "credits", fmt.Sprintf("%.1f GB", u.Bandwidth.Usage/1e9))
	add("Cloudinary", "  storage", u.Storage.Credits, 0, "credits", fmt.Sprintf("%.2f GB, %d assets", u.Storage.Usage/1e9, u.Resources))
	add("Cloudinary", "  transformations", u.Transformations.Credits, 0, "credits", fmt.Sprintf("%.0f", u.Transformations.Usage))

	// Daily bandwidth trend for the last 7 days (the per-date API only accepts yesterday or older).
	var trend []string
	for i := 7; i >= 1; i-- {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		var du struct {
			Bandwidth struct {
				Usage float64 `json:"usage"`
			} `json:"bandwidth"`
		}
		if err := getJSON("https://api.cloudinary.com/v1_1/"+name+"/usage?date="+d, &du, auth); err == nil {
			trend = append(trend, fmt.Sprintf("%s=%.2f", d[5:], du.Bandwidth.Usage/1e9))
		}
	}
	if len(trend) > 0 {
		add("Cloudinary", "  bandwidth GB/day (7d)", 0, 0, "", strings.Join(trend, " "))
	}
}

// ---------------- TiDB + paid APIs (from api_usage_daily) ----------------

func checkDatabase(db *sql.DB) {
	if db == nil {
		fail("TiDB", fmt.Errorf("no database connection"))
		return
	}

	var schema string
	var mb float64
	if err := db.QueryRow("SELECT DATABASE()").Scan(&schema); err != nil {
		fail("TiDB", err)
		return
	}
	if err := db.QueryRow("SELECT IFNULL(SUM(data_length+index_length),0)/1048576 FROM information_schema.tables WHERE table_schema = ?", schema).Scan(&mb); err != nil {
		fail("TiDB", err)
	} else {
		add("TiDB", "row storage", mb/1024, lim.TiDB.FreeRowStorageGB, "GB", fmt.Sprintf("%.1f MB; Request Units only visible in TiDB console", mb))
	}

	rows, err := db.Query(`SELECT provider, SUM(calls), SUM(cost_usd) FROM api_usage_daily WHERE day LIKE ? GROUP BY provider`, monthOf+"%")
	if err != nil {
		fail("Vision/OpenAI", err)
		return
	}
	defer rows.Close()
	got := map[string][2]float64{}
	for rows.Next() {
		var p string
		var calls, cost float64
		if rows.Scan(&p, &calls, &cost) == nil {
			got[p] = [2]float64{calls, cost}
		}
	}
	v := got["google_vision"]
	billable := v[0] - lim.GoogleVision.FreeUnits
	if billable < 0 {
		billable = 0
	}
	add("Google Vision", "OCR units "+monthOf, v[0], lim.GoogleVision.FreeUnits, "units", fmt.Sprintf("≈ $%.2f after free %.0f", billable*lim.GoogleVision.USDPer1000/1000, lim.GoogleVision.FreeUnits))
	o := got["openai"]
	add("OpenAI", "cost "+monthOf, o[1], lim.OpenAI.MonthlyBudgetUSD, "USD", fmt.Sprintf("%.0f calls; soft budget, not a free tier", o[0]))
}

// ---------------- cron-job.org ----------------

func checkCronJobs(key string) {
	if key == "" {
		add("cron-job.org", "jobs", 0, 0, "", "CRONJOB_API_KEY not set, skipped")
		return
	}
	var r struct {
		Jobs []struct {
			Title         string `json:"title"`
			Enabled       bool   `json:"enabled"`
			LastStatus    int    `json:"lastStatus"`
			LastExecution int64  `json:"lastExecution"`
		} `json:"jobs"`
	}
	if err := getJSON("https://api.cron-job.org/jobs", &r, func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+key) }); err != nil {
		fail("cron-job.org", err)
		return
	}
	sort.Slice(r.Jobs, func(i, j int) bool { return r.Jobs[i].Title < r.Jobs[j].Title })
	for _, j := range r.Jobs {
		st := "INFO"
		note := fmt.Sprintf("enabled=%v, last run %s", j.Enabled, time.Unix(j.LastExecution, 0).Format("01-02 15:04"))
		if !j.Enabled || j.LastStatus != 1 {
			st = "WARN"
			note += fmt.Sprintf(", lastStatus=%d (1 = OK)", j.LastStatus)
		}
		checks = append(checks, Check{Service: "cron-job.org", Metric: j.Title, Status: st, Note: note})
	}
}

// FormatTable renders a report as a plain-text table (used by cmd/usage_check).
func FormatTable(r Report) string {
	var sb strings.Builder
	icon := map[string]string{"OK": "✅", "WARN": "⚠️ ", "OVER": "🔴", "ERROR": "❌", "INFO": "  "}
	fmt.Fprintf(&sb, "Service usage check — %s (free limits verified %s)\n\n", r.CheckedAt.Format("2006-01-02 15:04"), r.LimitsVerifiedAt)
	fmt.Fprintf(&sb, "%-3s %-14s %-36s %-24s %s\n", "", "SERVICE", "METRIC", "USED / FREE LIMIT", "NOTE")
	for _, c := range r.Checks {
		val := ""
		switch {
		case c.Limit > 0:
			val = fmt.Sprintf("%.2f / %.0f %s (%.0f%%)", c.Used, c.Limit, c.Unit, c.Used/c.Limit*100)
		case c.Unit != "":
			val = fmt.Sprintf("%.2f %s", c.Used, c.Unit)
		}
		fmt.Fprintf(&sb, "%-3s %-14s %-36s %-24s %s\n", icon[c.Status], c.Service, c.Metric, val, c.Note)
	}
	fmt.Fprintf(&sb, "\nSUMMARY: %s\n", r.Summary)
	return sb.String()
}
