package app

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func historyDetailForTest(t *testing.T, h http.Handler, cookie string, id uint) (RequestLog, requestPayload) {
	t.Helper()
	w := call(h, "GET", fmt.Sprintf("/api/requests/%d", id), "", cookie)
	var value struct {
		Request RequestLog     `json:"request"`
		Detail  requestPayload `json:"detail"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &value) != nil {
		t.Fatal("detail failed", w.Body.String())
	}
	return value.Request, value.Detail
}

func TestRequestHistoryLiveStreamAndMemoryDetail(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	started, first, finish := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var firstOnce, finishOnce sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-first:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"live\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"}}],\"usage\":{\"prompt_tokens\":17,\"completion_tokens\":1}}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-finish:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":17,\"completion_tokens\":3}}\n\ndata: [DONE]\n\n")
	}))
	token := createGroup(t, h, cookie, []Channel{createChannel(t, h, cookie, "live-upstream", upstream.URL, "openai")}, "priority")
	gateway := httptest.NewServer(h)
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		firstOnce.Do(func() { close(first) })
		finishOnce.Do(func() { close(finish) })
		gateway.Close()
		upstream.Close()
	}()
	req, _ := http.NewRequestWithContext(ctx, "POST", gateway.URL+"/v1/chat/completions", strings.NewReader(`{"model":"my-model","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}],"metadata":{"api_key":"hidden-request-secret"}}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	type result struct {
		response *http.Response
		err      error
	}
	response := make(chan result, 1)
	go func() { resp, err := http.DefaultClient.Do(req); response <- result{resp, err} }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream did not start")
	}
	row := latestRequestForTest(t, a)
	live, detail := historyDetailForTest(t, h, cookie, row.ID)
	if live.State != "running" || live.Status != 0 || live.Model != "my-model" || !detail.Available || !strings.Contains(detail.RequestBody, "[已隐藏]") || strings.Contains(detail.RequestBody, "hidden-request-secret") {
		t.Fatal("incorrect live request", live.State, detail.RequestBody)
	}
	stats := call(h, "GET", "/api/overview", "", cookie)
	var overview object
	if json.Unmarshal(stats.Body.Bytes(), &overview) != nil || integer(overview["errors"]) != 0 {
		t.Fatal("in-flight request counted as failure")
	}
	firstOnce.Do(func() { close(first) })
	var received result
	select {
	case received = <-response:
	case <-time.After(5 * time.Second):
		t.Fatal("first stream frame did not arrive")
	}
	if received.err != nil {
		t.Fatal(received.err)
	}
	defer received.response.Body.Close()
	if _, err := bufio.NewReader(received.response.Body).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	live, detail = historyDetailForTest(t, h, cookie, row.ID)
	if live.State != "streaming" || live.FirstByteMS == nil || live.InputTokens != 17 || !strings.Contains(detail.ResponseBody, "hello") || len(detail.Attempts) != 1 {
		t.Fatal("live response was not updated", live, detail)
	}
	for range 10 {
		historyDetailForTest(t, h, cookie, row.ID)
	}
	finishOnce.Do(func() { close(finish) })
	if _, err := io.ReadAll(received.response.Body); err != nil {
		t.Fatal(err)
	}
	final, detail := historyDetailForTest(t, h, cookie, row.ID)
	if final.State != "completed" || final.Status != 200 || final.OutputTokens != 3 || final.FinishedAt == nil || detail.Attempts[0].Status != 200 {
		t.Fatal("stream completion was not finalized", final, detail)
	}
	for _, table := range []any{&RequestLog{}, &RequestDetail{}} {
		var count int64
		if err := a.DB.Model(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatal("request or contents persisted", count, err)
		}
	}
}

func TestRequestHistoryPaginationFiltersAndEviction(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	rows := make([]RequestLog, 65)
	for i := range rows {
		rows[i] = RequestLog{RequestID: fmt.Sprintf("req-history-%03d", i), Model: fmt.Sprintf("model-%03d", i), Status: 200}
		if i%10 == 0 {
			rows[i].Status = 502
		}
		trace := a.beginRequestTrace(&rows[i])
		a.finishRequestTrace(trace, &rows[i])
	}
	for _, path := range []string{"/api/requests?page=1", "/api/requests/1"} {
		if w := call(h, "GET", path, "", ""); w.Code != 401 {
			t.Fatal("unauthenticated history exposed")
		}
	}
	var recent []RequestLog
	w := call(h, "GET", "/api/requests", "", cookie)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &recent) != nil || len(recent) != 50 {
		t.Fatal("dashboard cache response incorrect", w.Body.String())
	}
	var page struct {
		Items []RequestLog
		Total int64
	}
	w = call(h, "GET", "/api/requests?page=2&page_size=30", "", cookie)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || page.Total != 50 || len(page.Items) != 20 || page.Items[0].ID != rows[34].ID || page.Items[19].ID != rows[15].ID {
		t.Fatal("cache pagination incorrect", w.Body.String())
	}
	w = call(h, "GET", "/api/requests?page=1&q=req-history-020&state=completed", "", cookie)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || page.Total != 0 {
		t.Fatal("combined filters incorrect")
	}
	w = call(h, "GET", "/api/requests?page=1&q=REQ-HISTORY-020&state=failed", "", cookie)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || page.Total != 1 {
		t.Fatal("case-insensitive search incorrect")
	}
	for _, query := range []string{"page=0", "page=-1", "page=abc", "page_size=201", "page_size=0", "state=invalid"} {
		if w := call(h, "GET", "/api/requests?"+query, "", cookie); w.Code != 400 {
			t.Fatal("invalid query accepted", query)
		}
	}
	if w := call(h, "GET", fmt.Sprintf("/api/requests/%d", rows[0].ID), "", cookie); w.Code != 404 || !strings.Contains(w.Body.String(), "内存缓存") {
		t.Fatal("eviction not explained", w.Body.String())
	}
	for _, path := range []string{"/api/requests/clear", "/api/requests/clear/preview"} {
		if w := call(h, "POST", path, `{}`, cookie); w.Code != 404 {
			t.Fatal("obsolete clear API remains", w.Code)
		}
	}
}

func TestRequestHistoryDateRangeFiltersRecentAndSummaryRecords(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	now := time.Now()
	today := usageDay(now).Format("2006-01-02")

	a.mu.Lock()
	a.cacheFinishedRequest(RequestLog{ID: 1, RequestID: "older-request", CreatedAt: now.AddDate(0, 0, -2), Status: 200}, requestPayload{})
	a.cacheFinishedRequest(RequestLog{ID: 2, RequestID: "today-request", CreatedAt: now, Status: 200}, requestPayload{})
	a.mu.Unlock()

	var page struct {
		Items []RequestLog `json:"items"`
		Total int          `json:"total"`
	}
	query := "start=" + today + "&end=" + today + "&page=1&page_size=20"
	response := call(h, "GET", "/api/requests?"+query, "", cookie)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].RequestID != "today-request" {
		t.Fatal("recent request date filter incorrect", response.Body.String())
	}

	rows := []RequestSummary{
		{ID: 10, CreatedAt: now.AddDate(0, 0, -2), Data: jsonString(object{"request": RequestLog{ID: 10, RequestID: "older-summary"}})},
		{ID: 11, CreatedAt: now, Data: jsonString(object{"request": RequestLog{ID: 11, RequestID: "today-summary"}})},
		{ID: 12, RequestID: "req_12345678901234567890", CreatedAt: now.AddDate(0, 0, -2), Data: jsonString(object{"request": RequestLog{ID: 12, RequestID: "req_12345678901234567890"}})},
	}
	if err := a.DB.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	response = call(h, "GET", "/api/request-summaries?"+query, "", cookie)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].RequestID != "today-summary" {
		t.Fatal("historical summary date filter incorrect", response.Body.String())
	}
	response = call(h, "GET", "/api/request-summaries?q=req_12345678901234567890&range=24h&page=1", "", cookie)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].RequestID != "req_12345678901234567890" {
		t.Fatal("full request ID search was restricted by the date range", response.Body.String())
	}
	a.cacheFinishedRequest(RequestLog{ID: 12, RequestID: rows[2].RequestID, CreatedAt: rows[2].CreatedAt, Status: 200}, requestPayload{})
	for _, path := range []string{"requests", "request-summaries"} {
		for _, dates := range []string{"range=24h", query} {
			response = call(h, "GET", "/api/"+path+"?q="+rows[2].RequestID+"&match=exact&"+dates, "", cookie)
			if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Total != 0 || len(page.Items) != 0 {
				t.Fatal("selected request ID escaped the date range", path, dates, response.Body.String())
			}
		}
	}
}

func TestRequestHistoryMixedTimeZones(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	start := usageDay(time.Now()).AddDate(0, 0, -2)
	end := start.AddDate(0, 0, 1)
	for i, at := range []time.Time{start.Add(-1), start.UTC(), start.Add(2 * time.Hour).UTC(), end.Add(-1).UTC(), end, end.Add(2 * time.Hour).UTC()} {
		id := fmt.Sprintf("time-%d", i)
		log := RequestLog{ID: uint(i + 1), RequestID: id, CreatedAt: at, Status: 200, State: "completed", Protocol: id}
		a.cacheFinishedRequest(log, requestPayload{})
		if err := saveRequestSummary(a.DB, log, &log, requestPayload{}, RuntimeOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	date := start.Format("2006-01-02")
	query := "?start=" + date + "&end=" + date
	want := []string{"time-1", "time-2", "time-3"}
	for _, path := range []string{"requests", "request-summaries", "request-filter-options", "request-record-stats"} {
		response := call(h, "GET", "/api/"+path+query+"&source=history", "", cookie)
		var result struct {
			Items     []RequestLog
			Search    []string
			Protocols []requestRecordDistribution
		}
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body.String())
		}
		got := result.Search
		for _, row := range result.Items {
			got = append(got, row.RequestID)
		}
		for _, item := range result.Protocols {
			got = append(got, item.ID)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: Beijing date returned %v, want %v", path, got, want)
		}
	}
}

func TestHistoryFilterOptionsAndSearchUseSummaryMetadata(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	now := time.Now()
	rows := make([]RequestSummary, 1000)
	for i := range rows {
		id := uint(i + 1)
		rows[i] = RequestSummary{ID: id, RequestID: fmt.Sprintf("req-%d", id), Model: fmt.Sprintf("model-%d", id), UpstreamModel: "upstream", ChannelName: "channel", AccountName: "account", KeyName: "key", Protocol: "openai", MetadataVersion: 2, CreatedAt: now, Data: "{"}
	}
	if err := a.DB.CreateInBatches(rows, 100).Error; err != nil {
		t.Fatal(err)
	}
	response := call(h, "GET", "/api/request-filter-options?source=history&range=24h", "", cookie)
	var options requestFilterOptions
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &options) != nil || len(options.Models) != len(rows)+1 {
		t.Fatal("filter options decoded historical JSON or omitted records", response.Code, response.Body.String())
	}
	for _, mode := range []string{"", "&match=exact"} {
		response = call(h, "GET", "/api/request-summaries?key=missing&page=1"+mode, "", cookie)
		var page struct{ Total int }
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Total != 0 {
			t.Fatal("nonmatching rows decoded historical JSON", response.Code, response.Body.String())
		}
	}
}

func TestRequestSummaryRetentionAcrossTimeZones(t *testing.T) {
	a := testApp(t)
	now := usageDay(time.Now()).Add(12 * time.Hour)
	cutoff := now.AddDate(0, 0, -7)
	rows := []RequestSummary{
		{ID: 1, CreatedAt: cutoff.Add(-time.Hour).In(time.FixedZone("east", 14*3600))},
		{ID: 2, CreatedAt: cutoff.UTC()},
		{ID: 3, CreatedAt: cutoff.Add(time.Hour).UTC()},
	}
	if err := a.DB.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if err := trimRequestSummaries(a.DB, now, RuntimeOptions{RequestDigestDays: 7}); err != nil {
		t.Fatal(err)
	}
	var kept []uint
	if err := a.DB.Model(&RequestSummary{}).Order("id").Pluck("id", &kept).Error; err != nil || !slices.Equal(kept, []uint{2, 3}) {
		t.Fatalf("incorrect retention at mixed UTC offsets: %v, %v", kept, err)
	}
}

func TestRequestSummaryAgeCleanupRunsDuringMaintenance(t *testing.T) {
	a := testApp(t)
	now := time.Now()
	options := RuntimeOptions{RequestDigestDays: 7, RequestDigestLimit: 10}
	old := RequestSummary{ID: 1, CreatedAt: now.AddDate(0, 0, -8), Data: `{"request":{}}`}
	if err := a.DB.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	log := RequestLog{ID: 2, RequestID: "current-summary", CreatedAt: now, Status: 200, State: "completed"}
	if err := saveRequestSummary(a.DB, log, &log, requestPayload{}, options); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := a.DB.Model(&RequestSummary{}).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("summary write performed age cleanup: count=%d error=%v", count, err)
	}
	if err := trimRequestSummaries(a.DB, now, options); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Model(&RequestSummary{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("maintenance did not remove expired summary: count=%d error=%v", count, err)
	}
}

func TestRequestHistoryDimensionFiltersRecentAndSummaryRecords(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)

	matching := RequestLog{RequestID: "req-filter-match", KeyName: "production", Model: "gpt-main", UpstreamModel: "gpt-upstream", ChannelName: "primary-channel", AccountName: "main-account", Protocol: "openai", Stream: true, State: "completed", Status: 200, CreatedAt: time.Now()}
	other := RequestLog{RequestID: "req-filter-other", KeyName: "testing", Model: "gpt-main", ChannelName: "primary-channel", Protocol: "openai", Stream: false, State: "completed", Status: 200, CreatedAt: time.Now()}
	a.mu.Lock()
	a.cacheFinishedRequest(matching, requestPayload{})
	a.cacheFinishedRequest(other, requestPayload{})
	a.mu.Unlock()

	var page struct {
		Items []RequestLog `json:"items"`
		Total int          `json:"total"`
	}
	query := "key=prod&model=gpt-upstream&channel=main-account&protocol=openai&request_type=stream&page=1&page_size=20"
	response := call(h, "GET", "/api/requests?"+query, "", cookie)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].RequestID != matching.RequestID {
		t.Fatal("recent request dimension filters incorrect", response.Body.String())
	}

	for index, log := range []RequestLog{matching, other} {
		row := RequestSummary{ID: uint(100 + index), RequestID: log.RequestID, Model: log.Model, ChannelName: log.ChannelName, KeyName: log.KeyName, State: log.State, CreatedAt: log.CreatedAt, Data: jsonString(object{"request": log})}
		if err := a.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	query = "key=prod&model=gpt-upstream&channel=main-account&protocol=openai&request_type=stream&page=1"
	response = call(h, "GET", "/api/request-summaries?"+query, "", cookie)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].RequestID != matching.RequestID {
		t.Fatal("historical summary upstream model and account filters incorrect", response.Body.String())
	}
	for _, path := range []string{"/api/requests?request_type=invalid", "/api/request-summaries?request_type=invalid"} {
		if response := call(h, "GET", path, "", cookie); response.Code != 400 {
			t.Fatal("invalid request type accepted", path, response.Code)
		}
	}
}

func TestRequestHistoryRolling24HourRangeFiltersRecentAndSummaryRecords(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	now := time.Now()
	logs := []RequestLog{
		{ID: 1, RequestID: "older-than-24h", State: "completed", Status: 200, CreatedAt: now.Add(-30 * time.Hour)},
		{ID: 2, RequestID: "within-24h", State: "completed", Status: 200, CreatedAt: now.Add(-23 * time.Hour)},
	}
	a.mu.Lock()
	for _, log := range logs {
		a.cacheFinishedRequest(log, requestPayload{})
	}
	a.mu.Unlock()

	var page struct {
		Items []RequestLog `json:"items"`
		Total int          `json:"total"`
	}
	response := call(h, "GET", "/api/requests?range=24h&page=1&page_size=20", "", cookie)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].RequestID != "within-24h" {
		t.Fatal("rolling range did not filter recent requests", response.Body.String())
	}

	rows := []RequestSummary{
		{ID: 10, RequestID: logs[0].RequestID, CreatedAt: logs[0].CreatedAt, Data: jsonString(object{"request": logs[0]})},
		{ID: 11, RequestID: logs[1].RequestID, CreatedAt: logs[1].CreatedAt, Data: jsonString(object{"request": logs[1]})},
	}
	if err := a.DB.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	response = call(h, "GET", "/api/request-summaries?range=24h&page=1", "", cookie)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].RequestID != "within-24h" {
		t.Fatal("rolling range did not filter historical summaries", response.Body.String())
	}
}

func TestRequestSummaryFilteredPaginationAndUnicodeKey(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	now := time.Now()
	rows := make([]RequestSummary, 0, 310)
	for id := uint(1); id <= 310; id++ {
		model := "other"
		if id%2 == 0 {
			model = "upstream-match"
		}
		log := RequestLog{ID: id, KeyName: "Équipe", UpstreamModel: model, CreatedAt: now}
		rows = append(rows, RequestSummary{ID: id, KeyName: log.KeyName, CreatedAt: now, Data: jsonString(object{"request": log})})
	}
	if err := a.DB.CreateInBatches(rows, 50).Error; err != nil {
		t.Fatal(err)
	}
	for _, expected := range []struct {
		page, count int
		first, last uint
	}{{1, 50, 310, 212}, {2, 50, 210, 112}, {4, 5, 10, 2}, {5, 0, 0, 0}} {
		response := call(h, "GET", fmt.Sprintf("/api/request-summaries?key=%%C3%%A9quipe&model=upstream-match&page=%d", expected.page), "", cookie)
		var result struct {
			Items []RequestLog `json:"items"`
			Total int          `json:"total"`
		}
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Total != 155 || len(result.Items) != expected.count {
			t.Fatalf("filtered page %d incorrect: %d %s", expected.page, response.Code, response.Body.String())
		}
		if expected.count > 0 && (result.Items[0].ID != expected.first || result.Items[len(result.Items)-1].ID != expected.last) {
			t.Fatalf("filtered page %d has wrong ordering", expected.page)
		}
	}
}

func TestRecentFullRequestIDSearchIgnoresDateRange(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	const id = "req_AbCdEfGhIjKlMnOpQrSt"
	a.mu.Lock()
	a.cacheFinishedRequest(RequestLog{ID: 1, RequestID: id, Status: 200, CreatedAt: time.Now().Add(-48 * time.Hour)}, requestPayload{})
	a.mu.Unlock()
	for _, query := range []struct {
		id    string
		total int
	}{{id, 1}, {strings.ToLower(id), 0}} {
		response := call(h, "GET", "/api/requests?range=24h&q="+query.id+"&page=1", "", cookie)
		var result struct{ Total int }
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Total != query.total {
			t.Fatalf("full request ID search incorrect: %d %s", response.Code, response.Body.String())
		}
	}
}

func TestRequestHistoryListsAllCachedRequestsWithoutPaging(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	a.mu.Lock()
	for id := uint(1); id <= 50; id++ {
		a.cacheFinishedRequest(RequestLog{ID: id, RequestID: fmt.Sprintf("finished-%d", id), Model: "shared-model", State: "completed", Status: 200}, requestPayload{})
	}
	a.mu.Unlock()
	for i := range 51 {
		log := RequestLog{RequestID: fmt.Sprintf("active-%d", i), Model: "shared-model"}
		a.beginRequestTrace(&log)
	}
	response := call(h, "GET", "/api/requests", "", cookie)
	var all []RequestLog
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &all) != nil || len(all) != 101 {
		t.Fatal("unpaged request list omitted cached records", response.Body.String())
	}
	for _, test := range []struct {
		query string
		want  int
	}{
		{"q=&state=", 101},
		{"q=SHARED-MODEL&state=", 101},
		{"q=&state=running", 51},
		{"q=&state=completed", 50},
	} {
		response := call(h, "GET", "/api/requests?"+test.query, "", cookie)
		var result struct {
			Items  []RequestLog `json:"items"`
			Total  int          `json:"total"`
			Active int          `json:"active"`
		}
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || len(result.Items) != test.want || result.Total != test.want || result.Active != 51 {
			t.Fatalf("request list truncated or filters changed: %s: %s", test.query, response.Body.String())
		}
	}
}

func TestRequestFilterOptionsCoverRecordsBeyondTheCurrentPage(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	now := time.Now()
	a.mu.Lock()
	for index := range 25 {
		id := fmt.Sprintf("recent-%02d", index)
		a.cacheFinishedRequest(RequestLog{ID: uint(index + 1), RequestID: id, KeyName: "key-" + id, Model: "model-" + id, UpstreamModel: "upstream-" + id, ChannelName: "channel-" + id, AccountName: "account-" + id, CreatedAt: now, Status: 200}, requestPayload{})
	}
	a.mu.Unlock()
	for index := range 65 {
		id := fmt.Sprintf("history-%02d", index)
		log := RequestLog{ID: uint(index + 100), RequestID: id, KeyName: "key-" + id, Model: "model-" + id, UpstreamModel: "upstream-" + id, ChannelName: "channel-" + id, AccountName: "account-" + id, CreatedAt: now, Status: 200}
		row := RequestSummary{ID: log.ID, RequestID: id, KeyName: log.KeyName, Model: log.Model, ChannelName: log.ChannelName, CreatedAt: now, Data: jsonString(object{"request": log})}
		if err := a.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	for _, source := range []struct {
		name string
		id   string
	}{{"recent", "recent-00"}, {"history", "history-00"}} {
		response := call(h, "GET", "/api/request-filter-options?source="+source.name, "", cookie)
		var options requestFilterOptions
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &options) != nil {
			t.Fatalf("%s options failed: %d %s", source.name, response.Code, response.Body.String())
		}
		for _, value := range []struct {
			values []string
			want   string
		}{{options.Search, source.id}, {options.Keys, "key-" + source.id}, {options.Models, "upstream-" + source.id}, {options.Channels, "account-" + source.id}} {
			found := false
			for _, item := range value.values {
				if item == value.want {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("%s options omit record beyond first page value %q", source.name, value.want)
			}
		}
	}
}

func TestRequestSummaryFilteredPageReturnsFullLog(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	log := RequestLog{ID: 1, RequestID: "req_full_summary", KeyName: "billing-key", Model: "priced-model", UpstreamModel: "up", AccountName: "account", Protocol: "openai", Stream: true, Status: 200, State: "completed", CreatedAt: time.Now(), InputTokens: 123, OutputTokens: 45, CostMicros: 678, CostStatus: "estimated"}
	if err := saveRequestSummary(a.DB, log, &log, requestPayload{}, RuntimeOptions{}); err != nil {
		t.Fatal(err)
	}
	log.ID, log.RequestID, log.Protocol, log.Stream = 2, "req_sync", "", false
	if err := saveRequestSummary(a.DB, log, &log, requestPayload{}, RuntimeOptions{}); err != nil {
		t.Fatal(err)
	}
	for query, id := range map[string]uint{
		"key=billing&request_type=stream": 1,
		"match=exact&key=billing-key&q=up&model=up&channel=account&protocol=OpenAI&request_type=stream": 1,
		"match=exact&protocol=unknown&request_type=sync":                                                2,
	} {
		response := call(h, "GET", "/api/request-summaries?"+query, "", cookie)
		var result struct {
			Items    []RequestLog
			Total    int
			OldestID uint `json:"oldest_id"`
		}
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Total != 1 || result.OldestID != id || len(result.Items) != 1 {
			t.Fatalf("%s: %d %s", query, response.Code, response.Body.String())
		}
		item := result.Items[0]
		if item.ID != id || item.InputTokens != 123 || item.OutputTokens != 45 || item.CostMicros != 678 || item.CostStatus != "estimated" {
			t.Fatalf("incomplete filtered summary: %+v", item)
		}
	}
}

func TestRequestSummaryProtocolIndexUpgradeIsIdempotent(t *testing.T) {
	a := testApp(t)
	if err := a.DB.Migrator().DropIndex(&RequestSummary{}, "idx_request_summaries_protocol_nocase"); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Exec("CREATE INDEX idx_request_summaries_protocol ON request_summaries(protocol)").Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := a.DB.AutoMigrate(&RequestSummary{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"idx_request_summaries_protocol", "idx_request_summaries_protocol_nocase"} {
		if !a.DB.Migrator().HasIndex(&RequestSummary{}, name) {
			t.Fatalf("migration lost protocol index %q", name)
		}
	}
	for name, wantCollation := range map[string]string{
		"idx_request_summaries_protocol":        "BINARY",
		"idx_request_summaries_protocol_nocase": "NOCASE",
	} {
		var collation string
		if err := a.DB.Raw("SELECT coll FROM pragma_index_xinfo(?) WHERE name = 'protocol' AND key = 1", name).Scan(&collation).Error; err != nil {
			t.Fatal(err)
		}
		if !strings.EqualFold(collation, wantCollation) {
			t.Fatalf("index %q uses %q collation, want %q", name, collation, wantCollation)
		}
	}
	var indexCount int64
	if err := a.DB.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?", "idx_request_summaries_protocol_nocase").Scan(&indexCount).Error; err != nil {
		t.Fatal(err)
	}
	if indexCount != 1 {
		t.Fatalf("repeated migration created %d NOCASE indexes", indexCount)
	}
	rows, err := a.DB.Raw(`EXPLAIN QUERY PLAN SELECT id FROM request_summaries WHERE protocol = ? COLLATE NOCASE`, "OpenAI").Rows()
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var id, parent, unused int
	var detail string
	for rows.Next() {
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(detail, "idx_request_summaries_protocol_nocase") {
			return
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	t.Fatal("protocol exact query did not use the case-insensitive index")
}

func TestRecentRequestOptionsRefreshWithListSnapshot(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	now := time.Now()
	add := func(i int) {
		id := fmt.Sprintf("request-%03d", i)
		a.cacheFinishedRequest(RequestLog{ID: uint(i), RequestID: id, Model: "model-" + id, KeyName: "key-" + id, ChannelName: "channel-" + id, CreatedAt: now, Status: 200}, requestPayload{})
	}
	for i := 1; i <= finishedRequestLimit; i++ {
		add(i)
	}
	for i := 0; i < 2; i++ {
		if i == 1 {
			add(finishedRequestLimit + 1)
		}
		res := call(h, "GET", "/api/requests?page=1&page_size=1&range=24h&match=exact&key=key-request-002&include_options=1", "", cookie)
		var page struct {
			Items   []RequestLog
			Options requestFilterOptions
		}
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].ID != 2 {
			t.Fatal(res.Body.String())
		}
		for prefix, values := range map[string][]string{"": page.Options.Search, "model-": page.Options.Models, "key-": page.Options.Keys, "channel-": page.Options.Channels} {
			if slices.Contains(values, prefix+"request-001") != (i == 0) || slices.Contains(values, prefix+"request-051") != (i == 1) {
				t.Fatalf("snapshot %d: unexpected %s options %v", i, prefix, values)
			}
		}
	}
}

func TestRequestSummaryMetadataBackfillBatchesAndRejectsInvalidValues(t *testing.T) {
	a := testApp(t)
	rows := make([]RequestSummary, 1004)
	for i := range 1000 {
		rows[i] = RequestSummary{ID: uint(i + 1), Data: jsonString(object{"request": RequestLog{Protocol: "openai", InputTokens: 12, OutputTokens: 3, CostMicros: 45, CostStatus: "known"}})}
	}
	rows[1000] = RequestSummary{ID: 1001, Data: `{"request":{"protocol":"openai","input_tokens":"invalid"}}`}
	rows[1001] = RequestSummary{ID: 1002, MetadataVersion: 1, Data: `{"request":{"protocol":"anthropic","input_tokens":2,"output_tokens":3,"cost_micros":9,"cost_status":"partial"}}`}
	rows[1002] = RequestSummary{ID: 1003, Data: "{"}
	rows[1003] = RequestSummary{ID: 1004, MetadataVersion: 1, Data: `{"request":{"protocol":"openai","input_tokens":null,"output_tokens":null,"cost_micros":null,"cost_status":null}}`}
	if err := a.DB.CreateInBatches(rows, 100).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateRequestSummaryMetadata(a.DB); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Exec("CREATE TRIGGER reject_repeat_summary_backfill BEFORE UPDATE ON request_summaries WHEN OLD.metadata_version = 2 BEGIN SELECT RAISE(ABORT, 'metadata already migrated'); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateRequestSummaryMetadata(a.DB); err != nil {
		t.Fatal(err)
	}
	var saved RequestSummary
	if err := a.DB.First(&saved, 1002).Error; err != nil || saved.MetadataVersion != 2 || saved.InputTokens != 2 || saved.OutputTokens != 3 || saved.CostMicros != 9 || saved.CostStatus != "partial" {
		t.Fatalf("metadata not backfilled: %+v, %v", saved, err)
	}
	saved = RequestSummary{}
	if err := a.DB.First(&saved, 1004).Error; err != nil || saved.MetadataVersion != 2 || saved.InputTokens != 0 || saved.OutputTokens != 0 || saved.CostMicros != 0 || saved.CostStatus != "" {
		t.Fatalf("JSON null metadata was not treated as an empty value: %+v, %v", saved, err)
	}
	var pending int64
	if err := a.DB.Model(&RequestSummary{}).Where("metadata_version < 2").Count(&pending).Error; err != nil || pending != 2 {
		t.Fatalf("invalid summaries were marked complete: pending=%d, err=%v", pending, err)
	}
}

func TestRequestSummaryExactORFiltersUseIndexes(t *testing.T) {
	a := testApp(t)
	queries := []string{
		`SELECT id FROM request_summaries WHERE request_id = ? OR model = ? OR upstream_model = ? OR channel_name = ? OR key_name = ? OR client_ip = ? OR error = ?`,
		`SELECT id FROM request_summaries WHERE model = ? OR upstream_model = ?`,
		`SELECT id FROM request_summaries WHERE channel_name = ? OR account_name = ?`,
	}
	for _, query := range queries {
		var plan []struct{ Detail string }
		args := make([]any, strings.Count(query, "?"))
		for i := range args {
			args[i] = "same"
		}
		if err := a.DB.Raw("EXPLAIN QUERY PLAN "+query, args...).Scan(&plan).Error; err != nil {
			t.Fatal(err)
		}
		indexedBranches := 0
		for _, row := range plan {
			if strings.Contains(row.Detail, "SEARCH request_summaries USING INDEX") {
				indexedBranches++
			}
		}
		if indexedBranches != len(args) {
			t.Fatalf("exact OR query indexed %d of %d branches: %s: %+v", indexedBranches, len(args), query, plan)
		}
	}
	actual := `SELECT id FROM request_summaries
		WHERE created_at >= ? AND created_at <= ?
		AND (model = ? OR upstream_model = ?) ORDER BY id DESC LIMIT 50`
	var plan []struct{ Detail string }
	if err := a.DB.Raw("EXPLAIN QUERY PLAN "+actual, time.Now().Add(-24*time.Hour), time.Now(), "same", "same").Scan(&plan).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range plan {
		t.Log(row.Detail)
	}
}

func TestRequestExactOptionsAndLegacySearch(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	for i, suffix := range []string{"", "-2", "X"} {
		row := RequestLog{ID: uint(i + 1), RequestID: "req-example" + suffix, Model: "model" + suffix, UpstreamModel: "up" + suffix, KeyName: "prod" + suffix, ChannelName: "cn" + suffix, AccountName: "account" + suffix, Status: 200, CreatedAt: time.Now()}
		a.cacheFinishedRequest(row, requestPayload{})
		if err := saveRequestSummary(a.DB, row, &row, requestPayload{}, RuntimeOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, source := range []string{"requests", "request-summaries"} {
		for _, query := range []string{"key=prod", "model=model", "model=up", "channel=cn", "channel=account", "q=req-example", "q=model"} {
			for mode, want := range map[string]int{"": 3, "&match=exact": 1} {
				response := call(h, "GET", "/api/"+source+"?"+query+mode, "", cookie)
				var page struct{ Total int }
				if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Total != want {
					t.Fatalf("%s %s%s: %d matches, want %d", source, query, mode, page.Total, want)
				}
			}
		}
	}
}

func TestFullRequestIDShapedManualExactSearchMatchesEveryField(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	const value = "req_AbCdEfGhIjKlMnOpQrSt"
	log := RequestLog{ID: 20, RequestID: "req_differentidentifier123456", Model: value, UpstreamModel: "up-model", KeyName: value, ChannelName: value, AccountName: "account", Protocol: "openai", CreatedAt: time.Now(), Status: 200}
	a.mu.Lock()
	a.cacheFinishedRequest(log, requestPayload{})
	a.mu.Unlock()
	if err := saveRequestSummary(a.DB, log, &log, requestPayload{}, RuntimeOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"requests", "request-summaries"} {
		for _, field := range []string{"q", "key", "model", "channel"} {
			response := call(h, "GET", "/api/"+source+"?match=exact&"+field+"="+url.QueryEscape(value), "", cookie)
			var result struct{ Total int }
			if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Total != 1 {
				t.Fatalf("exact full-shaped value failed source=%s field=%s: %d %s", source, field, response.Code, response.Body.String())
			}
		}
	}
}

func TestRequestLongOptionsRoundTrip(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	for i, model := range []string{strings.Repeat("m", 161), strings.Repeat("超", 200) + "a", strings.Repeat("超", 200) + "b", " model "} {
		a.cacheFinishedRequest(RequestLog{ID: uint(i + 1), Model: model, Status: 404, CreatedAt: time.Now()}, requestPayload{})
	}
	res := call(h, "GET", "/api/request-filter-options?source=recent", "", cookie)
	var options requestFilterOptions
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &options) != nil || len(options.Models) != 4 || !slices.Equal(options.Models, options.Search) {
		t.Fatal(res.Body.String())
	}
	for _, value := range options.Models {
		for _, field := range []string{"model", "q"} {
			response := call(h, "GET", "/api/requests?match=exact&"+field+"="+url.QueryEscape(value), "", cookie)
			var page struct{ Total int }
			if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Total != 1 {
				t.Fatalf("option %q failed: %s", value, response.Body.String())
			}
		}
	}
}

func TestRequestSummaryScanReleasesConnection(t *testing.T) {
	a := testApp(t)
	db, err := a.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	rows := make([]RequestSummary, 260)
	for i := range rows {
		rows[i] = RequestSummary{ID: uint(i + 1), CreatedAt: time.Now(), Data: `{"request":{"model":"demo"}}`}
	}
	if err := a.DB.CreateInBatches(rows, 50).Error; err != nil {
		t.Fatal(err)
	}
	count := 0
	err = scanRequestSummaries(a.DB.Model(&RequestSummary{}).Select("id", "data"), 0, func(row RequestSummary) error {
		if db.Stats().InUse != 0 || row.ID != uint(len(rows)-count) {
			t.Fatalf("row %d: connection still held or invalid batch order", row.ID)
		}
		count++
		return nil
	})
	if err != nil || count != len(rows) {
		t.Fatalf("scanned %d summaries: %v", count, err)
	}
}

func TestCorruptHistoricalSummaryIsSkippedWithWarning(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	now := time.Now()
	valid := RequestLog{ID: 1, RequestID: "valid-summary", Model: "good-model", Protocol: "openai", CreatedAt: now, Status: 200, State: "completed"}
	if err := saveRequestSummary(a.DB, valid, &valid, requestPayload{}, RuntimeOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Create(&RequestSummary{ID: 2, RequestID: "broken-summary", CreatedAt: now, Data: "{broken"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateRequestSummaryMetadata(a.DB); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/request-summaries?page=1", "/api/request-summaries?match=exact&model=good-model", "/api/request-filter-options?source=history", "/api/request-analysis?days=1", "/api/request-record-stats?range=24h"} {
		response := call(h, "GET", path, "", cookie)
		var result map[string]any
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result["data_warning"] != "部分历史摘要损坏，已跳过 1 条" {
			t.Fatalf("corrupt history failed to degrade gracefully at %s: %d %s", path, response.Code, response.Body.String())
		}
		if strings.HasPrefix(path, "/api/request-summaries?") {
			items, _ := result["items"].([]any)
			if result["total"] != float64(1) || len(items) != 1 {
				t.Fatalf("corrupt summary changed valid pagination: %s", response.Body.String())
			}
		}
	}
	if response := call(h, "GET", "/api/request-summaries/2", "", cookie); response.Code != 500 {
		t.Fatalf("corrupt summary detail did not return an explicit error: %d %s", response.Code, response.Body.String())
	}
}

func TestCorruptLegacySummaryDoesNotShiftPages(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	now := time.Now()
	rows := []RequestSummary{
		{ID: 52, CreatedAt: now, Data: `{"request":null}`},
		{ID: 53, CreatedAt: now, Data: `{"request":{"stream":"invalid"}}`},
		{ID: 54, CreatedAt: now, Data: `{`},
		{ID: 55, MetadataVersion: 1, CreatedAt: now, Data: `{"request":{"stream":"invalid"}}`},
	}
	for i := uint(1); i <= 51; i++ {
		log := RequestLog{ID: i, Model: "valid"}
		rows = append(rows, RequestSummary{ID: i, CreatedAt: now, Data: jsonString(object{"request": log})})
	}
	if err := a.DB.CreateInBatches(rows, 50).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		for _, mode := range []string{"", "&match=exact"} {
			for page, want := range []int{50, 1} {
				path := fmt.Sprintf("/api/request-summaries?model=valid&page=%d%s", page+1, mode)
				response := call(h, "GET", path, "", cookie)
				var result struct {
					Items   []RequestLog
					Total   int
					Warning string `json:"data_warning"`
				}
				if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Total != 51 || len(result.Items) != want || result.Items[0].ID != uint(51-page*50) || result.Warning != "部分历史摘要损坏，已跳过 4 条" {
					t.Fatalf("bad page for %s: %d %s", path, response.Code, response.Body.String())
				}
			}
		}
		if err := migrateRequestSummaryMetadata(a.DB); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRequestSummaryLimitTrimRunsOnlyAfterOverflowAndRollbackDoesNotChangeCount(t *testing.T) {
	a := testApp(t)
	options := RuntimeOptions{RequestDigestLimit: 1}
	finish := func(id string) uint {
		t.Helper()
		log := RequestLog{RequestID: id, Status: 200, CostStatus: "known"}
		trace := a.beginRequestTrace(&log)
		if err := a.finishRequestTraceWithOptions(trace, &log, &options); err != nil {
			t.Fatal(err)
		}
		return log.ID
	}

	finish("first")
	if a.summaryCount != 1 {
		t.Fatalf("summary count after first commit = %d, want 1", a.summaryCount)
	}
	if err := a.DB.Exec("CREATE TRIGGER reject_summary_limit_trim BEFORE DELETE ON request_summaries BEGIN SELECT RAISE(ABORT, 'fixture'); END").Error; err != nil {
		t.Fatal(err)
	}
	finish("rollback")
	var count int64
	if err := a.DB.Model(&RequestSummary{}).Count(&count).Error; err != nil || count != 1 || a.summaryCount != 1 {
		t.Fatalf("failed trim changed stored or cached count: rows=%d cached=%d err=%v", count, a.summaryCount, err)
	}
	if err := a.DB.Exec("DROP TRIGGER reject_summary_limit_trim").Error; err != nil {
		t.Fatal(err)
	}
	secondID := finish("second")
	var ids []uint
	if err := a.DB.Model(&RequestSummary{}).Order("id").Pluck("id", &ids).Error; err != nil || len(ids) != 1 || ids[0] != secondID || a.summaryCount != 1 {
		t.Fatalf("overflow was not trimmed to the newest summary: ids=%v cached=%d err=%v", ids, a.summaryCount, err)
	}
}

func TestHistoryOptionsChangeWhenOnlyLaterPagesTurnOver(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	now := time.Now()
	var rows []RequestSummary
	for id := uint(1); id <= 262; id++ {
		if id == 2 {
			continue
		}
		log := RequestLog{ID: id, Model: fmt.Sprintf("model-%d", id), CreatedAt: now, Protocol: "openai", InputTokens: 10, Status: 200}
		rows = append(rows, RequestSummary{ID: id, Model: log.Model, CreatedAt: now, Data: jsonString(object{"request": log})})
	}
	if err := a.DB.CreateInBatches(rows, 50).Error; err != nil {
		t.Fatal(err)
	}
	for _, oldest := range []uint{1, 2} {
		if oldest == 2 {
			log := RequestLog{ID: 2, Model: "model-2", CreatedAt: now, Protocol: "openai", InputTokens: 10, Status: 200}
			if err := saveRequestSummary(a.DB, log, &log, requestPayload{}, RuntimeOptions{RequestDigestLimit: len(rows)}); err != nil {
				t.Fatal(err)
			}
			if err := trimRequestSummaryLimit(a.DB, len(rows)); err != nil {
				t.Fatal(err)
			}
		}
		var page struct {
			Items    []RequestLog
			Total    int
			OldestID uint `json:"oldest_id"`
		}
		res := call(h, "GET", "/api/request-summaries?range=24h&match=exact&page=1", "", cookie)
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &page) != nil || page.Total != len(rows) || len(page.Items) != 50 || page.Items[0].ID != 262 || page.OldestID != oldest {
			t.Fatalf("unexpected first page: %d rows, oldest %d", page.Total, page.OldestID)
		}
		res = call(h, "GET", "/api/request-filter-options?source=history&range=24h", "", cookie)
		var options requestFilterOptions
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &options) != nil || len(options.Models) != len(rows) || slices.Contains(options.Models, "model-1") != (oldest == 1) || slices.Contains(options.Models, "model-2") != (oldest == 2) {
			t.Fatalf("incorrect options after rollover: %d rows", len(options.Models))
		}
	}
	res := call(h, "GET", "/api/request-record-stats?range=24h", "", cookie)
	var stats struct{ Protocols []requestRecordDistribution }
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &stats) != nil || len(stats.Protocols) != 1 || stats.Protocols[0].Tokens != int64(10*len(rows)) {
		t.Fatalf("incomplete protocol batches: %s", res.Body.String())
	}
}

func TestRequestHistoryCancellationAndAttempts(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	failure := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer failure.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"cancel\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"first\"}}]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer upstream.Close()
	token := createGroup(t, h, cookie, []Channel{createChannel(t, h, cookie, "failure", failure.URL, "openai"), createChannel(t, h, cookie, "working", upstream.URL, "openai")}, "priority")
	gateway := httptest.NewServer(h)
	defer gateway.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", gateway.URL+"/v1/chat/completions", strings.NewReader(`{"model":"my-model","stream":true,"messages":[{"role":"user","content":"hello"}]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	response.Body.Close()
	var row RequestLog
	for i := 0; i < 100; i++ {
		row = latestRequestForTest(t, a)
		if row.State == "cancelled" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if row.State != "cancelled" || row.Status != 499 {
		t.Fatal("cancelled request remained running", row.State, row.Status)
	}
	_, detail := historyDetailForTest(t, h, cookie, row.ID)
	if len(detail.Attempts) != 3 || detail.Attempts[0].Status != 503 || detail.Attempts[1].Status != 503 || detail.Attempts[2].Status != 499 {
		t.Fatal("retry or cancellation history lost", detail.Attempts)
	}
}

func TestRequestHistoryRestartAndBodyBounds(t *testing.T) {
	dir := t.TempDir()
	config := Config{DataDir: dir, AdminPassword: "test-password-12345"}
	a, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	finished := RequestLog{RequestID: "finished", Status: 200, InputTokens: 100, CostMicros: 123}
	trace := a.beginRequestTrace(&finished)
	trace.setRequest(finished, object{"input": "memory-only"})
	a.finishRequestTrace(trace, &finished)
	ongoing := RequestLog{RequestID: "ongoing"}
	a.beginRequestTrace(&ongoing)
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	rows, active := a.requestSummaries()
	if len(rows) != 0 || active != 0 {
		t.Fatal("request cache survived restart")
	}
	if _, _, found := a.cachedRequestDetail(finished.ID); found {
		t.Fatal("request body survived restart")
	}
	var day RequestDay
	if err := a.DB.First(&day).Error; err != nil || day.Requests != 1 || day.InputTokens != 100 || day.CostMicros != 123 {
		t.Fatal("restart lost usage", day, err)
	}
	body, truncated := boundedLogJSON(object{"api_key": "never-expose", "nested": []any{object{"refresh_token": "never-expose"}}, "text": strings.Repeat("x", requestBodyLimit*2)})
	if !truncated || len(body) > requestBodyLimit || strings.Contains(body, "never-expose") {
		t.Fatal("request body bounds or redaction failed")
	}
	trace = &requestTrace{log: RequestLog{CreatedAt: time.Now(), Stream: true}}
	trace.appendResponse([]byte(strings.Repeat("z", requestBodyLimit*2)))
	if len(trace.response) > requestBodyLimit || !trace.payload().ResponseTruncated {
		t.Fatal("response capture is unbounded")
	}
}
