package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const fbGraphBase = "https://graph.facebook.com/v21.0"

var fbHTTPClient = &http.Client{Timeout: 25 * time.Second}
var digitsOnlyRe = regexp.MustCompile(`\d+`)

type fbAPIError struct {
	Error struct {
		Message      string `json:"message"`
		Type         string `json:"type"`
		Code         int    `json:"code"`
		ErrorUserMsg string `json:"error_user_msg"`
	} `json:"error"`
}

func fbGetJSON(endpoint string, params url.Values, out interface{}) error {
	reqURL := fbGraphBase + endpoint
	if len(params) > 0 {
		reqURL += "?" + params.Encode()
	}
	resp, err := fbHTTPClient.Get(reqURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var fbErr fbAPIError
		if json.Unmarshal(body, &fbErr) == nil && fbErr.Error.Message != "" {
			if fbErr.Error.ErrorUserMsg != "" {
				return fmt.Errorf("%s (%s)", fbErr.Error.ErrorUserMsg, fbErr.Error.Message)
			}
			return fmt.Errorf("%s", fbErr.Error.Message)
		}
		return fmt.Errorf("facebook HTTP %d: %s", resp.StatusCode, string(body))
	}
	return json.Unmarshal(body, out)
}

func fbPostForm(endpoint string, form url.Values, out interface{}) error {
	resp, err := fbHTTPClient.PostForm(fbGraphBase+endpoint, form)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var fbErr fbAPIError
		if json.Unmarshal(body, &fbErr) == nil && fbErr.Error.Message != "" {
			if fbErr.Error.ErrorUserMsg != "" {
				return fmt.Errorf("%s (%s)", fbErr.Error.ErrorUserMsg, fbErr.Error.Message)
			}
			return fmt.Errorf("%s", fbErr.Error.Message)
		}
		return fmt.Errorf("facebook HTTP %d: %s", resp.StatusCode, string(body))
	}
	if out != nil {
		return json.Unmarshal(body, out)
	}
	return nil
}

type fbActionMetric struct {
	ActionType string `json:"action_type"`
	Value      string `json:"value"`
}

type fbInsightRow struct {
	Impressions        string           `json:"impressions"`
	Reach              string           `json:"reach"`
	Clicks             string           `json:"clicks"`
	CTR                string           `json:"ctr"`
	CPC                string           `json:"cpc"`
	CPM                string           `json:"cpm"`
	Spend              string           `json:"spend"`
	Actions            []fbActionMetric `json:"actions"`
	CostPerActionType  []fbActionMetric `json:"cost_per_action_type"`
}

type fbCampaignRaw struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Status          string `json:"status"`
	EffectiveStatus string `json:"effective_status"`
	Objective       string `json:"objective"`
	DailyBudget     string `json:"daily_budget"`
	CreatedTime     string `json:"created_time"`
	StartTime       string `json:"start_time"`
	StopTime        string `json:"stop_time"`
	AdSets          struct {
		Data []struct {
			DailyBudget string `json:"daily_budget"`
			StartTime   string `json:"start_time"`
			EndTime     string `json:"end_time"`
		} `json:"data"`
	} `json:"adsets"`
	Insights        struct {
		Data []fbInsightRow `json:"data"`
	} `json:"insights"`
}

type FBAdsCampaignItem struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Status          string  `json:"status"`
	EffectiveStatus string  `json:"effective_status"`
	Objective       string  `json:"objective"`
	DailyBudget     int64   `json:"daily_budget"`
	CreatedTime     string  `json:"created_time"`
	StartTime       string  `json:"start_time"`
	StopTime        string  `json:"stop_time"`
	Spend           float64 `json:"spend"`
	Impressions     int64   `json:"impressions"`
	Reach           int64   `json:"reach"`
	Clicks          int64   `json:"clicks"`
	CTR             float64 `json:"ctr"`
	CPC             float64 `json:"cpc"`
	CPM             float64 `json:"cpm"`
	MessagesStarted int64   `json:"messages_started"`
	MessagesReplied int64   `json:"messages_replied"`
	PostEngagements int64   `json:"post_engagements"`
	LinkClicks      int64   `json:"link_clicks"`
	CostPerMessage  float64 `json:"cost_per_message"`
	Efficiency      string  `json:"efficiency"`       // good | average | poor | no_data
	EfficiencyLabel string  `json:"efficiency_label"` // human-readable Vietnamese badge
}

func parseFloat(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

func parseInt64(s string) int64 {
	v, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return v
}

func parseBalanceFromDisplayString(display string) int64 {
	// Example: "Số dư hiện có (347.857 ₫ (VND))"
	start := strings.Index(display, "(")
	if start >= 0 {
		sub := display[start+1:]
		if end := strings.Index(sub, "₫"); end >= 0 {
			sub = sub[:end]
		}
		digits := strings.Join(digitsOnlyRe.FindAllString(sub, -1), "")
		if digits != "" {
			return parseInt64(digits)
		}
	}
	return 0
}

func evaluateCampaignEfficiency(item FBAdsCampaignItem) (string, string) {
	if item.Spend <= 0 && item.Impressions == 0 {
		return "no_data", "Chưa phát sinh chi phí"
	}
	if item.MessagesStarted > 0 {
		if item.CostPerMessage <= 15000 {
			return "good", "Hiệu quả tốt"
		}
		if item.CostPerMessage <= 35000 {
			return "average", "Trung bình"
		}
		return "poor", "Giá tin nhắn cao"
	}
	// Fallback when no messaging conversions are tracked
	if item.CTR >= 5.0 {
		return "good", "CTR cao"
	}
	if item.Spend >= 50000 && item.MessagesStarted == 0 && item.CTR < 2.0 {
		return "poor", "Cần tối ưu"
	}
	return "average", "Đang theo dõi"
}

// FBAdsOverview returns ad account balance, 7-day summary, campaigns with insights, and custom audiences.
// GET /salev2/api/fb-ads/overview
func (h *SaleV2Handler) FBAdsOverview(c *gin.Context) {
	if h.Cfg == nil || h.Cfg.FBAdsToken == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Chưa cấu hình FB_ADS_TOKEN trong môi trường máy chủ.",
		})
		return
	}

	adAccountID := h.Cfg.FBAdAccountID
	if adAccountID == "" {
		adAccountID = "act_274001369887577"
	}
	if !strings.HasPrefix(adAccountID, "act_") {
		adAccountID = "act_" + adAccountID
	}

	// 1. Account Balance & Info
	var acct struct {
		ID                   string `json:"id"`
		Name                 string `json:"name"`
		AccountStatus        int    `json:"account_status"`
		Currency             string `json:"currency"`
		Balance              string `json:"balance"`
		AmountSpent          string `json:"amount_spent"`
		SpendCap             string `json:"spend_cap"`
		FundingSourceDetails struct {
			DisplayString string `json:"display_string"`
		} `json:"funding_source_details"`
	}
	if err := fbGetJSON("/"+adAccountID, url.Values{
		"fields":       {"id,name,account_status,currency,balance,amount_spent,spend_cap,funding_source_details"},
		"access_token": {h.Cfg.FBAdsToken},
	}, &acct); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Không lấy được thông tin tài khoản quảng cáo: " + err.Error()})
		return
	}

	remainingBalance := parseBalanceFromDisplayString(acct.FundingSourceDetails.DisplayString)
	if remainingBalance == 0 {
		spendCap := parseInt64(acct.SpendCap)
		amountSpent := parseInt64(acct.AmountSpent)
		if spendCap > amountSpent {
			remainingBalance = spendCap - amountSpent
		}
	}

	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	if loc == nil {
		loc = time.FixedZone("Asia/Ho_Chi_Minh", 7*3600)
	}
	nowLocal := time.Now().In(loc)

	filterMode := strings.ToLower(strings.TrimSpace(c.DefaultQuery("filter", "active")))
	if filterMode != "active" && filterMode != "7d" && filterMode != "month" {
		filterMode = "active"
	}

	var periodStart time.Time
	var periodLabel string
	if filterMode == "month" {
		periodStart = nowLocal.AddDate(0, 0, -29)
		periodLabel = "1 tháng gần nhất"
	} else {
		periodStart = nowLocal.AddDate(0, 0, -6)
		periodLabel = "7 ngày gần nhất"
	}
	sinceDate := periodStart.Format("2006-01-02")
	untilDate := nowLocal.Format("2006-01-02")
	insightsField := fmt.Sprintf(`insights.time_range({"since":"%s","until":"%s"}){impressions,reach,clicks,ctr,cpc,cpm,spend,actions,cost_per_action_type}`, sinceDate, untilDate)

	// 2. Campaigns + Last 7 Days (including today) Insights
	var campResp struct {
		Data []fbCampaignRaw `json:"data"`
	}
	if err := fbGetJSON("/"+adAccountID+"/campaigns", url.Values{
		"fields":       {"id,name,status,effective_status,objective,daily_budget,created_time,start_time,stop_time,adsets{daily_budget,start_time,end_time}," + insightsField},
		"limit":        {"100"},
		"access_token": {h.Cfg.FBAdsToken},
	}, &campResp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Không lấy được danh sách chiến dịch: " + err.Error()})
		return
	}

	now := time.Now()
	var campaigns []FBAdsCampaignItem
	var totalSpend float64
	var totalImpressions, totalReach, totalClicks, totalMessages int64

	for _, raw := range campResp.Data {
		var row fbInsightRow
		if len(raw.Insights.Data) > 0 {
			row = raw.Insights.Data[0]
		}
		spend := parseFloat(row.Spend)
		impressions := parseInt64(row.Impressions)
		createdAt, errTime := time.Parse("2006-01-02T15:04:05-0700", raw.CreatedTime)
		isInPeriod := errTime == nil && !createdAt.Before(periodStart)

		startTime := raw.StartTime
		if startTime == "" && len(raw.AdSets.Data) > 0 {
			startTime = raw.AdSets.Data[0].StartTime
		}
		if startTime == "" {
			startTime = raw.CreatedTime
		}
		stopTime := raw.StopTime
		if stopTime == "" && len(raw.AdSets.Data) > 0 {
			stopTime = raw.AdSets.Data[0].EndTime
		}

		isExpired := false
		stopInPeriod := false
		if stopTime != "" {
			if stopAt, errStop := time.Parse("2006-01-02T15:04:05-0700", stopTime); errStop == nil {
				if stopAt.Before(now) {
					isExpired = true
				}
				if !stopAt.Before(periodStart) {
					stopInPeriod = true
				}
			}
		}
		isRunning := raw.EffectiveStatus == "ACTIVE" && !isExpired

		if filterMode == "active" {
			if !isRunning {
				continue
			}
		} else {
			if spend <= 0 && impressions == 0 && !isInPeriod && !stopInPeriod && !isRunning {
				continue
			}
		}

		effStatus := raw.EffectiveStatus
		if effStatus == "ACTIVE" && isExpired {
			effStatus = "COMPLETED"
		}

		dailyBudget := parseInt64(raw.DailyBudget)
		if dailyBudget == 0 && len(raw.AdSets.Data) > 0 {
			for _, as := range raw.AdSets.Data {
				dailyBudget += parseInt64(as.DailyBudget)
			}
		}

		item := FBAdsCampaignItem{
			ID:              raw.ID,
			Name:            raw.Name,
			Status:          raw.Status,
			EffectiveStatus: effStatus,
			Objective:       raw.Objective,
			DailyBudget:     dailyBudget,
			CreatedTime:     raw.CreatedTime,
			StartTime:       startTime,
			StopTime:        stopTime,
			Spend:           spend,
			Impressions:     impressions,
			Reach:           parseInt64(row.Reach),
			Clicks:          parseInt64(row.Clicks),
			CTR:             parseFloat(row.CTR),
			CPC:             parseFloat(row.CPC),
			CPM:             parseFloat(row.CPM),
		}

		for _, act := range row.Actions {
			val := parseInt64(act.Value)
			switch act.ActionType {
			case "onsite_conversion.messaging_conversation_started_7d":
				item.MessagesStarted = val
			case "onsite_conversion.messaging_conversation_replied_7d":
				item.MessagesReplied = val
			case "post_engagement":
				item.PostEngagements = val
			case "link_click":
				item.LinkClicks = val
			}
		}
		for _, cpa := range row.CostPerActionType {
			if cpa.ActionType == "onsite_conversion.messaging_conversation_started_7d" {
				item.CostPerMessage = parseFloat(cpa.Value)
			}
		}
		if item.CostPerMessage == 0 && item.MessagesStarted > 0 && item.Spend > 0 {
			item.CostPerMessage = item.Spend / float64(item.MessagesStarted)
		}

		item.Efficiency, item.EfficiencyLabel = evaluateCampaignEfficiency(item)
		campaigns = append(campaigns, item)

		totalSpend += item.Spend
		totalImpressions += item.Impressions
		totalReach += item.Reach
		totalClicks += item.Clicks
		totalMessages += item.MessagesStarted
	}

	sort.Slice(campaigns, func(i, j int) bool {
		return campaigns[i].CreatedTime > campaigns[j].CreatedTime
	})

	// 3. Custom / Lookalike Audiences
	var audResp struct {
		Data []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Subtype string `json:"subtype"`
		} `json:"data"`
	}
	_ = fbGetJSON("/"+adAccountID+"/customaudiences", url.Values{
		"fields":       {"id,name,subtype"},
		"limit":        {"25"},
		"access_token": {h.Cfg.FBAdsToken},
	}, &audResp)

	var avgCostPerMsg, avgCTR float64
	if totalMessages > 0 {
		avgCostPerMsg = totalSpend / float64(totalMessages)
	}
	if totalImpressions > 0 {
		avgCTR = (float64(totalClicks) / float64(totalImpressions)) * 100
	}

	c.JSON(http.StatusOK, gin.H{
		"filter":       filterMode,
		"period_label": periodLabel,
		"account": gin.H{
			"id":                acct.ID,
			"name":              acct.Name,
			"status":            acct.AccountStatus,
			"currency":          acct.Currency,
			"remaining_balance": remainingBalance,
			"display_balance":   acct.FundingSourceDetails.DisplayString,
			"pending_balance":   parseInt64(acct.Balance),
			"amount_spent":      parseInt64(acct.AmountSpent),
			"spend_cap":         parseInt64(acct.SpendCap),
		},
		"summary_7d": gin.H{
			"total_spend":          totalSpend,
			"total_impressions":    totalImpressions,
			"total_reach":          totalReach,
			"total_clicks":         totalClicks,
			"total_messages":       totalMessages,
			"avg_cost_per_message": avgCostPerMsg,
			"avg_ctr":              avgCTR,
			"campaign_count":       len(campaigns),
		},
		"campaigns": campaigns,
		"audiences": audResp.Data,
	})
}

// FBAdsPosts returns recent posts from the main Facebook Page for ad creation.
// GET /salev2/api/fb-ads/posts
func (h *SaleV2Handler) FBAdsPosts(c *gin.Context) {
	if h.Cfg == nil || h.Cfg.FBMainPageID == "" || h.Cfg.FBMainPageToken == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Chưa cấu hình FB_MAIN_PAGE_ID hoặc FB_MAIN_PAGE_TOKEN.",
		})
		return
	}

	var resp struct {
		Data []struct {
			ID           string `json:"id"`
			Message      string `json:"message"`
			CreatedTime  string `json:"created_time"`
			FullPicture  string `json:"full_picture"`
			PermalinkURL string `json:"permalink_url"`
		} `json:"data"`
	}
	if err := fbGetJSON("/"+h.Cfg.FBMainPageID+"/posts", url.Values{
		"fields":       {"id,message,created_time,full_picture,permalink_url"},
		"limit":        {"25"},
		"access_token": {h.Cfg.FBMainPageToken},
	}, &resp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Không lấy được bài viết từ Fanpage: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"posts": resp.Data})
}

type fbCreateAdRequest struct {
	PostID            string `json:"post_id" binding:"required"`
	CampaignName      string `json:"campaign_name" binding:"required"`
	DailyBudget       int64  `json:"daily_budget" binding:"required"`
	DurationDays      int    `json:"duration_days"`
	CustomAudienceID  string `json:"custom_audience_id"`
	AgeMin            int    `json:"age_min"`
	AgeMax            int    `json:"age_max"`
	Gender            string `json:"gender"` // all | male | female
	AdvantageAudience bool   `json:"advantage_audience"`
	Status            string `json:"status"` // PAUSED | ACTIVE
}

// FBAdsCreateCampaign creates Campaign -> AdSet -> AdCreative (from existing post) -> Ad.
// POST /salev2/api/fb-ads/campaigns
func (h *SaleV2Handler) FBAdsCreateCampaign(c *gin.Context) {
	if h.Cfg == nil || h.Cfg.FBAdsToken == "" || h.Cfg.FBMainPageID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Thiếu cấu hình FB_ADS_TOKEN hoặc FB_MAIN_PAGE_ID."})
		return
	}

	var req fbCreateAdRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dữ liệu không hợp lệ: " + err.Error()})
		return
	}
	if req.DailyBudget < 30000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Ngân sách hàng ngày tối thiểu là 30.000 ₫."})
		return
	}
	if req.AgeMin < 18 {
		req.AgeMin = 18
	}
	if req.AgeMax < req.AgeMin || req.AgeMax > 65 {
		req.AgeMax = 50
	}
	status := "PAUSED"
	if strings.ToUpper(req.Status) == "ACTIVE" {
		status = "ACTIVE"
	}

	adAccountID := h.Cfg.FBAdAccountID
	if adAccountID == "" {
		adAccountID = "act_274001369887577"
	}
	if !strings.HasPrefix(adAccountID, "act_") {
		adAccountID = "act_" + adAccountID
	}

	// Step 1: Create Campaign
	var campRes struct {
		ID string `json:"id"`
	}
	if err := fbPostForm("/"+adAccountID+"/campaigns", url.Values{
		"name":                                {req.CampaignName},
		"objective":                           {"OUTCOME_ENGAGEMENT"},
		"status":                              {status},
		"special_ad_categories":               {"[]"},
		"is_adset_budget_sharing_enabled":     {"false"},
		"access_token":                        {h.Cfg.FBAdsToken},
	}, &campRes); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Lỗi tạo Chiến dịch: " + err.Error()})
		return
	}

	// Step 2: Build Targeting & Create AdSet
	targeting := map[string]interface{}{
		"geo_locations": map[string]interface{}{
			"countries": []string{"VN"},
		},
		"age_min": req.AgeMin,
		"age_max": req.AgeMax,
	}
	switch req.Gender {
	case "male":
		targeting["genders"] = []int{1}
	case "female":
		targeting["genders"] = []int{2}
	}
	if req.CustomAudienceID != "" {
		targeting["custom_audiences"] = []map[string]string{{"id": req.CustomAudienceID}}
	}
	if req.AdvantageAudience {
		targeting["targeting_automation"] = map[string]int{"advantage_audience": 1}
	} else {
		targeting["targeting_automation"] = map[string]int{"advantage_audience": 0}
	}

	targetingJSON, _ := json.Marshal(targeting)
	promotedJSON, _ := json.Marshal(map[string]string{"page_id": h.Cfg.FBMainPageID})

	adsetParams := url.Values{
		"name":              {req.CampaignName + " - Nhóm"},
		"campaign_id":       {campRes.ID},
		"daily_budget":      {strconv.FormatInt(req.DailyBudget, 10)},
		"billing_event":     {"IMPRESSIONS"},
		"optimization_goal": {"CONVERSATIONS"},
		"bid_strategy":      {"LOWEST_COST_WITHOUT_CAP"},
		"destination_type":  {"MESSENGER"},
		"promoted_object":   {string(promotedJSON)},
		"targeting":         {string(targetingJSON)},
		"status":            {status},
		"access_token":      {h.Cfg.FBAdsToken},
	}
	if req.DurationDays > 0 {
		loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
		if loc == nil {
			loc = time.FixedZone("Asia/Ho_Chi_Minh", 7*3600)
		}
		now := time.Now().In(loc)
		adsetParams.Set("start_time", now.Format("2006-01-02T15:04:05-0700"))
		adsetParams.Set("end_time", now.AddDate(0, 0, req.DurationDays).Format("2006-01-02T15:04:05-0700"))
	}

	var adsetRes struct {
		ID string `json:"id"`
	}
	if err := fbPostForm("/"+adAccountID+"/adsets", adsetParams, &adsetRes); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"error":       "Lỗi tạo Nhóm quảng cáo: " + err.Error(),
			"campaign_id": campRes.ID,
		})
		return
	}

	// Step 3: Create AdCreative from existing Page post
	var creativeRes struct {
		ID string `json:"id"`
	}
	if err := fbPostForm("/"+adAccountID+"/adcreatives", url.Values{
		"name":            {req.CampaignName + " - Creative"},
		"object_story_id": {req.PostID},
		"access_token":    {h.Cfg.FBAdsToken},
	}, &creativeRes); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"error":       "Lỗi tạo Creative từ bài viết: " + err.Error(),
			"campaign_id": campRes.ID,
			"adset_id":    adsetRes.ID,
		})
		return
	}

	// Step 4: Create Ad
	creativeRefJSON, _ := json.Marshal(map[string]string{"creative_id": creativeRes.ID})
	var adRes struct {
		ID string `json:"id"`
	}
	if err := fbPostForm("/"+adAccountID+"/ads", url.Values{
		"name":         {req.CampaignName + " - Quảng cáo"},
		"adset_id":     {adsetRes.ID},
		"creative":     {string(creativeRefJSON)},
		"status":       {status},
		"access_token": {h.Cfg.FBAdsToken},
	}, &adRes); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"error":       "Lỗi tạo Quảng cáo: " + err.Error(),
			"campaign_id": campRes.ID,
			"adset_id":    adsetRes.ID,
			"creative_id": creativeRes.ID,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":      status,
		"campaign_id": campRes.ID,
		"adset_id":    adsetRes.ID,
		"creative_id": creativeRes.ID,
		"ad_id":       adRes.ID,
	})
}

// FBAdsToggleCampaignStatus pauses or activates a campaign.
// POST /salev2/api/fb-ads/campaigns/:id/status
func (h *SaleV2Handler) FBAdsToggleCampaignStatus(c *gin.Context) {
	if h.Cfg == nil || h.Cfg.FBAdsToken == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Chưa cấu hình FB_ADS_TOKEN."})
		return
	}
	campaignID := c.Param("id")
	var req struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Thiếu trạng thái mới."})
		return
	}
	status := strings.ToUpper(req.Status)
	if status != "ACTIVE" && status != "PAUSED" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Trạng thái chỉ hỗ trợ ACTIVE hoặc PAUSED."})
		return
	}

	if err := fbPostForm("/"+campaignID, url.Values{
		"status":       {status},
		"access_token": {h.Cfg.FBAdsToken},
	}, nil); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Không cập nhật được trạng thái: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"id": campaignID, "status": status})
}
