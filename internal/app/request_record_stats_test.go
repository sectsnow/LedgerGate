package app

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

func TestRequestRecordStats(t *testing.T) {
	a := testApp(t)
	router := a.Router()
	cookie := loginForTest(t, router)
	now := time.Now()
	hour := now.Truncate(time.Hour).Unix()
	today := usageDay(now).Unix()
	rows := []RequestHour{
		{Hour: hour, ChannelID: 1, ChannelName: "primary", Model: "model-a", Requests: 2, InputTokens: 100, OutputTokens: 20, DurationMS: 3000, CostMicros: 6500, CostPartialRequests: 1},
		{Hour: hour, ChannelID: 2, ChannelName: "fallback", Model: "model-a", Requests: 1, InputTokens: 25, OutputTokens: 5, DurationMS: 320, Errors: 1, CostUnknownRequests: 1},
		{Hour: today - 3*86400 + 3600, ChannelID: 1, ChannelName: "primary", Model: "model-b", Requests: 1, InputTokens: 500},
		{Hour: today - 8*86400, ChannelID: 2, Model: "stale", Requests: 100},
	}
	if err := a.DB.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	summaries := []RequestSummary{
		{ID: 100, CreatedAt: now, Data: jsonString(object{"request": RequestLog{Protocol: "openai", InputTokens: 100, OutputTokens: 25}})},
		{ID: 101, CreatedAt: now, Data: jsonString(object{"request": RequestLog{Protocol: "openai"}})},
		{ID: 102, CreatedAt: now, Data: jsonString(object{"request": RequestLog{Protocol: "anthropic", InputTokens: 12, OutputTokens: 6}})},
	}
	if err := a.DB.Create(&summaries).Error; err != nil {
		t.Fatal(err)
	}
	if response := call(router, "GET", "/api/request-record-stats", "", ""); response.Code != 401 {
		t.Fatalf("unauthenticated stats: %d", response.Code)
	}
	if response := call(router, "GET", "/api/request-record-stats?range=all", "", cookie); response.Code != 400 {
		t.Fatalf("invalid range: %d", response.Code)
	}
	if response := call(router, "GET", "/api/request-record-stats?range=24h&start=2026-12-01&end=2026-12-02", "", cookie); response.Code != 400 {
		t.Fatalf("mixed range parameters accepted: %d", response.Code)
	}
	read := func(period string) (result struct {
		Start                  int64                       `json:"start"`
		Step                   int64                       `json:"step"`
		Buckets                int                         `json:"buckets"`
		Series                 []requestRecordPoint        `json:"series"`
		Models                 []requestRecordDistribution `json:"models"`
		Channels               []requestRecordDistribution `json:"channels"`
		Protocols              []requestRecordDistribution `json:"protocols"`
		ProtocolsRetentionDays int                         `json:"protocols_retention_days"`
		ProtocolsLimit         int                         `json:"protocols_limit"`
	}) {
		t.Helper()
		response := call(router, "GET", "/api/request-record-stats?range="+period, "", cookie)
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil {
			t.Fatalf("stats %d: %s", response.Code, response.Body.String())
		}
		return result
	}
	hourly := read("24h")
	if hourly.Start != hour-23*3600 || hourly.Step != 3600 || hourly.Buckets != 24 || len(hourly.Series) != 1 || len(hourly.Models) != 1 || len(hourly.Channels) != 2 || len(hourly.Protocols) != 2 || hourly.ProtocolsRetentionDays != 7 || hourly.ProtocolsLimit != 5000 {
		t.Fatalf("unexpected hourly grouping: %+v", hourly)
	}
	point := hourly.Series[0]
	want := requestRecordPoint{At: hour, Requests: 3, Errors: 1, InputTokens: 125, OutputTokens: 25, DurationMS: 3320, CostMicros: 6500, CostUnknownRequests: 1, CostPartialRequests: 1}
	if point != want || hourly.Models[0].Requests != 3 || hourly.Models[0].Tokens != 150 {
		t.Fatalf("unexpected hourly totals: %+v, model %+v", point, hourly.Models[0])
	}
	if hourly.Protocols[0].ID != "openai" || hourly.Protocols[0].Requests != 2 || hourly.Protocols[0].Tokens != 125 {
		t.Fatalf("unexpected protocol distribution: %+v", hourly.Protocols)
	}
	daily := read("7d")
	if daily.Start != today-6*86400 || daily.Step != 86400 || daily.Buckets != 7 || len(daily.Series) != 2 || daily.Series[0].At != today-3*86400 || daily.Series[1].At != today || len(daily.Models) != 2 || daily.Models[0].Name != "model-b" || daily.Channels[0].Requests != 3 {
		t.Fatalf("unexpected daily grouping: %+v", daily)
	}
	date := func(value time.Time) string { return usageDay(value).Format("2006-01-02") }
	customResponse := call(router, "GET", "/api/request-record-stats?start="+date(now.AddDate(0, 0, -1))+"&end="+date(now)+"&granularity=hour", "", cookie)
	var custom struct {
		Start   int64                `json:"start"`
		Step    int64                `json:"step"`
		Buckets int                  `json:"buckets"`
		Series  []requestRecordPoint `json:"series"`
	}
	if customResponse.Code != 200 || json.Unmarshal(customResponse.Body.Bytes(), &custom) != nil || custom.Start != today-86400 || custom.Step != 3600 || custom.Buckets != int((hour-custom.Start)/3600+1) || len(custom.Series) != 1 || custom.Series[0].Requests != 3 {
		t.Fatalf("unexpected custom hourly range: %d %s %+v", customResponse.Code, customResponse.Body.String(), custom)
	}
	if response := call(router, "GET", "/api/request-record-stats?start=bad&end="+date(now)+"&granularity=day", "", cookie); response.Code != 400 {
		t.Fatalf("invalid custom date: %d", response.Code)
	}
	if response := call(router, "GET", "/api/request-record-stats?start="+date(now.AddDate(0, 0, -10))+"&end="+date(now)+"&granularity=hour", "", cookie); response.Code != 400 {
		t.Fatalf("hourly range longer than seven days: %d", response.Code)
	}
	if response := call(router, "GET", "/api/request-record-stats?granularity=week", "", cookie); response.Code != 400 {
		t.Fatalf("invalid granularity: %d", response.Code)
	}
	for _, query := range []string{"start=&end=", "range=24h&start=", "range=&end="} {
		if response := call(router, "GET", "/api/request-record-stats?"+query, "", cookie); response.Code != 400 {
			t.Fatalf("invalid range %q: %d", query, response.Code)
		}
	}
	if err := a.DB.Model(&Setting{ID: 1}).Update("request_summary_retention_days", 7).Error; err != nil {
		t.Fatal(err)
	}
	if limited := read("30d"); limited.Start != daily.Start || limited.Buckets != 7 || len(limited.Series) != 2 {
		t.Fatalf("unexpected retention limit: %+v", limited)
	}
}

func TestRequestRecordStatsEmptyAndBeijingDayBoundary(t *testing.T) {
	a := testApp(t)
	router := a.Router()
	cookie := loginForTest(t, router)
	now := time.Now()
	today := usageDay(now).Unix()
	empty := call(router, "GET", "/api/request-record-stats?range=7d", "", cookie)
	var result struct {
		Start   int64                `json:"start"`
		Buckets int                  `json:"buckets"`
		Series  []requestRecordPoint `json:"series"`
	}
	if empty.Code != 200 || json.Unmarshal(empty.Body.Bytes(), &result) != nil {
		t.Fatalf("empty stats %d %s", empty.Code, empty.Body.String())
	}
	if result.Start != today-6*86400 || result.Buckets != 7 || len(result.Series) != 0 {
		t.Fatalf("unexpected empty stats range: %+v", result)
	}
	rows := []RequestHour{
		{Hour: today - 86400 + 23*3600, ChannelID: 1, Model: "previous-day", Requests: 1},
		{Hour: today, ChannelID: 1, Model: "today", Requests: 1},
	}
	if err := a.DB.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	response := call(router, "GET", "/api/request-record-stats?range=7d&granularity=day", "", cookie)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || len(result.Series) != 2 || result.Series[0].At != today-86400 || result.Series[1].At != today {
		t.Fatalf("Beijing day boundary grouped incorrectly: %d %s %+v", response.Code, response.Body.String(), result)
	}
}

func TestRequestRecordStatsRejectsFutureDateRange(t *testing.T) {
	a := testApp(t)
	router := a.Router()
	cookie := loginForTest(t, router)
	future := usageDay(time.Now()).AddDate(0, 0, 2).Format("2006-01-02")
	if response := call(router, "GET", "/api/request-record-stats?start="+future+"&end="+future, "", cookie); response.Code != 400 {
		t.Fatalf("future date range accepted: %d", response.Code)
	}
}

func TestRequestRecordStatsIncludesDistributionCandidatesBeyondTokenTopFive(t *testing.T) {
	a := testApp(t)
	router := a.Router()
	cookie := loginForTest(t, router)
	hour := time.Now().Truncate(time.Hour).Unix()
	rows := make([]RequestHour, 6)
	for index := range rows {
		number := strconv.Itoa(index + 1)
		rows[index] = RequestHour{
			Hour: hour, ChannelID: uint(index + 1), ChannelName: "channel-" + number,
			Model: "model-" + number, Requests: 1,
			InputTokens: int64((6 - index) * 100), CostMicros: int64((index + 1) * 100),
		}
	}
	if err := a.DB.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	response := call(router, "GET", "/api/request-record-stats?range=24h", "", cookie)
	var result struct {
		Models   []requestRecordDistribution `json:"models"`
		Channels []requestRecordDistribution `json:"channels"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil {
		t.Fatalf("read distribution candidates: %d %s", response.Code, response.Body.String())
	}
	if len(result.Models) != 6 || result.Models[5].ID != "model-6" || len(result.Channels) != 6 || result.Channels[5].ID != "6" {
		t.Fatalf("cost-leading candidates were omitted: models=%+v channels=%+v", result.Models, result.Channels)
	}
}
