package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestRequestAnalysisUsesBoundedSummaryData(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	now := time.Now()
	firstToken := int64(140)
	attempts := []requestAttempt{
		{ChannelID: 7, ChannelName: "quality channel", StartedAt: now.Add(-time.Hour), Status: 503, UpstreamStatus: 429, CostMicros: intPointer(20)},
		{ChannelID: 7, ChannelName: "quality channel", StartedAt: now.Add(-time.Hour), Status: 200, FirstTokenMS: &firstToken, CostMicros: intPointer(80)},
	}
	data, err := json.Marshal(map[string]any{
		"request":              RequestLog{AccountName: "account A", ChannelName: "quality channel", Model: "model A", KeyName: "key A", Attempts: 2, CostMicros: 100, CostStatus: "estimated", CacheReadTokens: 30},
		"detail":               requestPayload{Attempts: attempts},
		"cache_savings_micros": int64(15),
	})
	if err != nil {
		t.Fatal(err)
	}
	row := RequestSummary{ID: 1, CreatedAt: now, Data: string(data), ChannelName: "quality channel", Model: "model A", KeyName: "key A"}
	if err := a.DB.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	w := call(h, "GET", "/api/request-analysis?days=7", "", cookie)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var result struct {
		Sampled    int `json:"sampled_requests"`
		Dimensions map[string][]struct {
			Unknown      int64 `json:"unknown_costs"`
			RetryCost    int64 `json:"retry_cost_micros"`
			CacheRead    int64 `json:"cache_read_tokens"`
			CacheSavings int64 `json:"cache_savings_micros"`
		} `json:"dimensions"`
		Channels []analysisChannel `json:"channels"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Sampled != 1 || len(result.Dimensions["model"]) != 1 || result.Dimensions["model"][0].RetryCost != 20 || result.Dimensions["model"][0].CacheRead != 30 || result.Dimensions["model"][0].CacheSavings != 15 || len(result.Channels) != 1 || result.Channels[0].Failures != 1 || result.Channels[0].RateLimits != 1 || result.Channels[0].P95FirstTokenMS == nil || *result.Channels[0].P95FirstTokenMS != firstToken {
		t.Fatalf("unexpected request analysis: %+v", result)
	}
	if response := call(h, "GET", "/api/request-analysis?days=31", "", cookie); response.Code != 400 {
		t.Fatalf("invalid period accepted: %d", response.Code)
	}
	if response := call(h, "GET", "/api/request-analysis", "", ""); response.Code != 401 {
		t.Fatalf("unauthenticated request accepted: %d", response.Code)
	}
}

func TestRequestAnalysisCoverageReportsEffectiveLimit(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	for _, test := range []struct {
		configuredLimit int
		coverage        string
	}{
		{configuredLimit: 2, coverage: "最近 2 条"},
		{configuredLimit: 5000, coverage: "最近 5000 条"},
		{configuredLimit: 10000, coverage: "最近 5000 条"},
		{configuredLimit: 0, coverage: "最近 5000 条"},
	} {
		updateRuntimeSettingForTest(t, a, object{"request_digest_limit": test.configuredLimit})
		w := call(h, "GET", "/api/request-analysis", "", cookie)
		var report requestAnalysisReport
		if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil || w.Code != 200 {
			t.Fatal(err, w.Code, w.Body.String())
		}
		if !strings.Contains(report.Coverage, test.coverage) {
			t.Fatalf("limit %d reported incorrect coverage: %q", test.configuredLimit, report.Coverage)
		}
	}
}

func TestRequestSummaryStoresOnlyQualifiedCacheSavings(t *testing.T) {
	a := testApp(t)
	finalAttempt := savingsLogForTest()
	log := finalAttempt
	log.ID = 88
	log.RequestID = "req_12345678901234567890"
	log.CreatedAt = time.Now()
	log.CostMicros, log.CostStatus = 500, "partial"
	log.CostSource = "fixture"
	if err := a.DB.Transaction(func(tx *gorm.DB) error {
		return saveRequestSummary(tx, log, &finalAttempt, requestPayload{}, RuntimeOptions{})
	}); err != nil {
		t.Fatal(err)
	}
	var row RequestSummary
	if err := a.DB.First(&row, "id = ?", log.ID).Error; err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Request RequestLog `json:"request"`
		Savings *int64     `json:"cache_savings_micros"`
	}
	if err := json.Unmarshal([]byte(row.Data), &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Savings == nil || *stored.Savings != 415 || stored.Request.CostStatus != "partial" || stored.Request.CostMicros != 500 || stored.Request.CostDetail != nil || stored.Request.CostSource != "" {
		t.Fatalf("unexpected sanitized savings summary: %+v", stored)
	}
	finalAttempt.CacheWriteRecorded = false
	if _, _, ok := cacheSavings(&finalAttempt); ok {
		t.Fatal("incomplete usage was accepted by cache savings estimator")
	}
}

func TestRequestSummaryRetainsIncompleteUsageWarning(t *testing.T) {
	a := testApp(t)
	log := RequestLog{ID: 89, RequestID: "req_incomplete_summary", CreatedAt: time.Now(), Status: 200, State: "completed", UsageWarning: "上游未返回完整的输入和输出 Token 用量"}
	if err := saveRequestSummary(a.DB, log, &log, requestPayload{}, RuntimeOptions{}); err != nil {
		t.Fatal(err)
	}
	var row RequestSummary
	if err := a.DB.First(&row, log.ID).Error; err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Request RequestLog `json:"request"`
	}
	if err := json.Unmarshal([]byte(row.Data), &stored); err != nil || stored.Request.UsageWarning == "" {
		t.Fatalf("incomplete usage warning was dropped: %s", row.Data)
	}
}

func TestRequestAnalysisRetryAttributionAndCoverage(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	now := time.Now().Add(-time.Minute)
	log := RequestLog{ID: 1, RequestID: "req_attribution", CreatedAt: now, Model: "retry", KeyName: "test", ChannelName: "B", AccountName: "beta", Status: 200, CostStatus: "partial", CostMicros: 100, Attempts: 3}
	attempts := []requestAttempt{
		{ChannelID: 1, ChannelName: "A", AccountName: "alpha", StartedAt: now, Status: 429, CostMicros: intPointer(20)},
		{ChannelID: 1, ChannelName: "A", AccountName: "alpha", StartedAt: now.Add(time.Second), Status: 503},
		{ChannelID: 2, ChannelName: "B", AccountName: "beta", StartedAt: now.Add(2 * time.Second), Status: 200, CostMicros: intPointer(80)},
	}
	if err := saveRequestSummary(a.DB, log, &log, requestPayload{Attempts: attempts}, RuntimeOptions{}); err != nil {
		t.Fatal(err)
	}
	// 另一模型有足够多的样本触发分批查询。
	var rows []RequestSummary
	for i := range 130 {
		rows = append(rows, RequestSummary{ID: uint(i + 2), RequestID: "other", CreatedAt: now, Model: "other", Data: `{"request":{"model":"other","cost_micros":1,"cost_status":"estimated"}}`})
	}
	if err := a.DB.CreateInBatches(&rows, 50).Error; err != nil {
		t.Fatal(err)
	}
	read := func(path string) requestAnalysisReport {
		t.Helper()
		w := call(h, "GET", "/api/request-analysis"+path, "", cookie)
		var report requestAnalysisReport
		if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil || w.Code != 200 {
			t.Fatal(err, w.Code, w.Body.String())
		}
		return report
	}
	if all := read(""); all.Sampled != 131 || len(all.Dimensions["model"]) != 2 {
		t.Fatal("batch cursor skipped data", all.Sampled)
	}
	report := read("?model=retry")
	if report.Sampled != 1 || len(report.Channels) != 2 {
		t.Fatal("model filter ignored", report.Sampled, report.Channels)
	}
	for _, kind := range []string{"channel", "account"} {
		group := report.Dimensions[kind]
		if len(group) != 2 || group[0].CostMicros != 80 || group[0].Unknown != 0 || group[0].RetryCostMicros != 0 || group[1].CostMicros != 20 || group[1].Unknown != 1 || group[1].Requests != 1 || group[1].RetryCostKnown != 1 || group[1].RetryCostUnknown != 1 {
			t.Fatalf("bad attribution for %s: %s", kind, jsonString(group))
		}
	}
	if report.Dimensions["account"][1].Name != "alpha" || report.Dimensions["channel"][1].Name != "A" {
		t.Fatal("original owner missing")
	}
	for _, kind := range []string{"model", "key"} {
		group := report.Dimensions[kind][0]
		if group.CostMicros != 100 || group.RetryCostMicros != 20 || group.UnknownPercent != 100 || group.RetryCostUnknown != 1 || group.Retried != 1 {
			t.Fatal("partial cost lost", kind, group)
		}
	}
	if ch := report.Channels[0]; ch.LongestFailureStreak != 2 || ch.RateLimitPercent != 50 {
		t.Fatal(ch)
	}
}

func TestAnalysisQualityOrderAndSpikes(t *testing.T) {
	now := time.Now()
	var ch analysisChannel
	for _, event := range []struct{ minute, code int }{{3, 503}, {1, 200}, {0, 503}, {2, 499}, {4, 429}} {
		ch.record(requestAttempt{Status: event.code, StartedAt: now.Add(time.Duration(event.minute) * time.Minute)}, now, time.UTC)
	}
	ch.finish()
	if ch.Cancelled != 1 || ch.Failures != 3 || ch.LongestFailureStreak != 2 || ch.RateLimitPercent != 25 {
		t.Fatal(ch)
	}
	for _, test := range []struct {
		days                      int
		truncated, unknown, spike bool
	}{{7, false, false, true}, {7, true, false, false}, {7, false, true, false}, {1, false, false, false}} {
		var v analysisUsage
		for range 3 {
			v.record(analysisSample{known: true, cost: 60}, false, false)
			v.record(analysisSample{known: true, cost: 15, unknown: test.unknown}, true, false)
		}
		v.compare(test.days, test.truncated)
		if v.Spike != test.spike || (v.Change != nil) != test.spike || (v.Change != nil && *v.Change != 50) {
			t.Fatal(test, v)
		}
	}
}
