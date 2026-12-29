package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFailoverAccountsForEachAttempt(t *testing.T) {
	for _, first := range []struct {
		name, usage, status string
		cost                int64
	}{
		{"priced", `,"usage":{"prompt_tokens":20,"completion_tokens":10}`, "estimated", 720},
		{"missing", "", "partial", 600},
	} {
		t.Run(first.name, func(t *testing.T) {
			a := testApp(t)
			h := a.Router()
			cookie := loginForTest(t, h)
			failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(503)
				_, _ = w.Write([]byte(`{"error":{"code":"insufficient_quota","message":"private response text"}` + first.usage + `}`))
			}))
			defer failing.Close()
			working := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { chatResponse(w) }))
			defer working.Close()
			primary := createChannel(t, h, cookie, "primary", failing.URL, "openai")
			secondary := createChannel(t, h, cookie, "secondary", working.URL, "openai")
			token := createGroup(t, h, cookie, []Channel{primary, secondary}, "weighted")
			account := Account{Name: "primary account", Enabled: true, Currency: "USD", CNYMode: "manual", CNYQuote: CNYQuote{CNYRate: floatPointer(1)}}
			if err := a.DB.Create(&account).Error; err != nil {
				t.Fatal(err)
			}
			if err := a.DB.Model(&primary).Update("account_id", account.ID).Error; err != nil {
				t.Fatal(err)
			}
			backup := Account{Name: "secondary account", Enabled: true, Currency: "USD", CNYMode: "manual", CNYQuote: CNYQuote{CNYRate: floatPointer(7.2)}}
			if err := a.DB.Create(&backup).Error; err != nil {
				t.Fatal(err)
			}
			if err := a.DB.Model(&secondary).Update("account_id", backup.ID).Error; err != nil {
				t.Fatal(err)
			}
			body := `{"model":"my-model","messages":[{"role":"user","content":"hi"}]}`
			if w := call(h, "POST", "/v1/chat/completions", body, token); w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			log := latestRequestForTest(t, a)
			if log.CostMicros != first.cost || log.CostStatus != first.status || log.InputTokens != 100 || log.OutputTokens != 50 || log.Attempts != 2 {
				t.Fatalf("unexpected request total %+v", log)
			}
			if log.CNYMicros == nil || *log.CNYMicros != first.cost-600+4320 || log.CNYPartial != (first.status == "partial") {
				t.Fatalf("each attempt must use its own account rate: %+v", log)
			}
			_, detail, ok := a.cachedRequestDetail(log.ID)
			if !ok || len(detail.Attempts) != 2 || detail.Attempts[0].UpstreamErrorCode != "insufficient_quota" || strings.Contains(detail.Attempts[0].Error, "private response text") {
				t.Fatalf("incorrect or unfiltered diagnostics: %+v", detail.Attempts)
			}
			var day KeyUsageDay
			var key APIKey
			if err := a.DB.First(&day).Error; err != nil || day.CostMicros != first.cost || day.Requests != 1 || day.UnknownCosts != 0 || (day.PartialCosts == 1) != (first.status == "partial") {
				t.Fatalf("incorrect day accounting %+v %v", day, err)
			}
			if err := a.DB.First(&key).Error; err != nil || key.UsedMicros != first.cost {
				t.Fatalf("incorrect cumulative accounting %+v %v", key, err)
			}
			if err := a.DB.Model(&key).Update("budget_micros", first.cost).Error; err != nil {
				t.Fatal(err)
			}
			if w := call(h, "POST", "/v1/chat/completions", body, token); w.Code != 429 {
				t.Fatal("budget was not enforced", w.Code, w.Body.String())
			}
			w := call(h, "GET", "/api/request-attempt-quality?model=my-model", "", cookie)
			var data struct{ Items []attemptQualityRow }
			if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || w.Code != 200 || len(data.Items) != 2 || data.Items[0].ChannelID != primary.ID || data.Items[0].Failures != 1 || data.Items[0].CostMicros != first.cost-600 || data.Items[1].Successes != 1 || data.Items[1].CostMicros != 600 {
				t.Fatalf("incorrect channel quality %d %s (%v)", w.Code, w.Body.String(), err)
			}
			var accountAttempt RequestAttemptHour
			if err := a.DB.First(&accountAttempt, "account_id = ?", account.ID).Error; err != nil || accountAttempt.Currency != "USD" || accountAttempt.CostMicros != first.cost-600 {
				t.Fatalf("incorrect account attribution %+v %v", accountAttempt, err)
			}
			var summary RequestSummary
			if err := a.DB.First(&summary, "id = ?", log.ID).Error; err != nil || !strings.Contains(summary.Data, `"upstream_error_kind":"quota"`) || strings.Contains(summary.Data, "private response text") || strings.Contains(summary.Data, "insufficient_quota") {
				t.Fatalf("incorrect persisted diagnostics %s (%v)", summary.Data, err)
			}
		})
	}
}

func TestAnalysisWriteFailurePreservesCoreAccounting(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	key := APIKey{Name: "analysis failure"}
	if err := a.DB.Create(&key).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Exec("CREATE TRIGGER invalid_insights BEFORE UPDATE OF insights ON request_hours BEGIN SELECT RAISE(ABORT, 'fixture'); END").Error; err != nil {
		t.Fatal(err)
	}
	log := RequestLog{RequestID: "req_analysis_failure", KeyID: key.ID, Status: 200, CostStatus: "estimated", CostMicros: 100}
	trace := a.beginRequestTrace(&log)
	if err := a.finishRequestTrace(trace, &log); err != nil {
		t.Fatal(err)
	}
	var use KeyUsageDay
	if err := a.DB.First(&use).Error; err != nil || use.CostMicros != 100 {
		t.Fatalf("analysis rolled back core accounting: %+v %v", use, err)
	}
	var summaries int64
	if err := a.DB.Model(&RequestSummary{}).Count(&summaries).Error; err != nil || summaries != 1 {
		t.Fatalf("analysis failure prevented summary persistence: count=%d, err=%v", summaries, err)
	}
	w := call(h, "GET", "/api/overview?scope=dashboard", "", cookie)
	var response struct{ Accounting accountingStatus }
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || response.Accounting.Usage != nil || response.Accounting.Diagnostics == nil || response.Accounting.Diagnostics.RequestID != log.RequestID {
		t.Fatal(w.Code, w.Body.String(), err)
	}
}

func TestSummaryWriteFailurePreservesAnalysis(t *testing.T) {
	a := testApp(t)
	key := APIKey{Name: "summary failure"}
	if err := a.DB.Create(&key).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Exec("CREATE TRIGGER invalid_request_summary BEFORE INSERT ON request_summaries BEGIN SELECT RAISE(ABORT, 'fixture'); END").Error; err != nil {
		t.Fatal(err)
	}
	log := RequestLog{RequestID: "req_summary_failure", KeyID: key.ID, Model: "model", Attempts: 1, Status: 200, CostStatus: "estimated", CostMicros: 100}
	trace := a.beginRequestTrace(&log)
	if err := a.finishRequestTrace(trace, &log); err != nil {
		t.Fatal(err)
	}
	var hour RequestHour
	if err := a.DB.First(&hour, "model = ?", "model").Error; err != nil || hour.ObservedRequests != 1 {
		t.Fatalf("summary failure rolled back analysis: %+v %v", hour, err)
	}
	var insights requestInsights
	if err := json.Unmarshal([]byte(hour.Insights), &insights); err != nil || insights.Samples != 1 {
		t.Fatalf("summary failure lost request insights: %+v %v", insights, err)
	}
	var summaries int64
	if err := a.DB.Model(&RequestSummary{}).Count(&summaries).Error; err != nil || summaries != 0 {
		t.Fatalf("failed summary was stored: count=%d err=%v", summaries, err)
	}
}
