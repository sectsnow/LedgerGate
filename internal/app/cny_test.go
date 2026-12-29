package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestCNYAutoAndFrozenCollection(t *testing.T) {
	a := testApp(t)
	var step atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/user/self":
			fmt.Fprintf(w, `{"data":{"quota":5000000,"used_quota":%d}}`, (5+step.Load())*500000)
		case "/api/log/self/stat":
			fmt.Fprintf(w, `{"data":{"quota":%d}}`, (step.Load()+1)*500000)
		case "/api/status":
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("New-Api-User") != "" {
				t.Error("public status sent credentials")
			}
			if step.Load() == 1 {
				w.WriteHeader(503)
				return
			}
			fmt.Fprintf(w, `{"data":{"price":%d,"usd_exchange_rate":7.2}}`, step.Load()+1)
		case "/api/v1/payment/checkout-info":
			if r.Header.Get("Authorization") != "Bearer test" {
				t.Error("missing payment auth")
			}
			currency := "CNY"
			if step.Load() == 3 {
				currency = "USD"
			}
			fmt.Fprintf(w, `{"data":{"methods":{"pay":{"currency":%q}},"balance_recharge_multiplier":0.2,"subscription_usd_to_cny_rate":9}}`, currency)
		case "/api/user/self/groups":
			fmt.Fprint(w, `{"data":{}}`)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	defer upstream.Close()
	h := a.Router()
	cookie := loginForTest(t, h)
	input := object{"name": "new", "kind": "newapi", "base_url": upstream.URL, "currency": "USD", "auth_mode": "token", "token": "test", "quota_per_unit": 500000, "interval_seconds": 300, "cny_mode": "auto", "enabled": true}
	if w := call(h, "POST", "/api/accounts", jsonString(input), cookie); w.Code != 400 {
		t.Fatal("unconfirmed payment currency", w.Code)
	}
	input["payment_currency"] = "CNY"
	if w := call(h, "POST", "/api/accounts", jsonString(input), cookie); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var acc *Account
	for i, want := range []float64{1, 2, 5} {
		step.Store(int32(i))
		var err error
		acc, err = a.checkAccount(context.Background(), 1)
		if err != nil || acc.TodayCNY == nil || *acc.TodayCNY != want || acc.CNYStale != (i == 1) || *acc.Balance != 10 || *acc.TodayUsed != float64(i+1) {
			t.Fatalf("step %d: %+v %v", i, acc, err)
		}
	}
	var rows []Snapshot
	if err := a.DB.Order("id").Find(&rows).Error; err != nil || len(rows) != 3 || *rows[0].CNYRate != 1 || *rows[2].CNYRate != 3 || !rows[1].CNYStale {
		t.Fatal(rows, err)
	}
	overview, err := a.accountOverview(time.Now())
	if err != nil || *overview[0].UsedCNY != 9 || *overview[0].TodayCNY != 5 || *overview[0].BalanceCNY != 30 || *overview[0].History[29].ConsumptionCNY != 5 {
		t.Fatal(overview, err)
	}
	acc.Kind = "sub2api"
	if rate := a.fetchCNYRate(context.Background(), acc); rate == nil || *rate != 5 {
		t.Fatal("wrong inverse multiplier")
	}
	step.Store(3)
	if a.fetchCNYRate(context.Background(), acc) != nil {
		t.Fatal("USD payment was treated as yuan")
	}
	input["cny_mode"], input["cny_rate"], input["payment_currency"] = "manual", 7.2, ""
	delete(input, "token")
	if w := call(h, "PUT", "/api/accounts/1", jsonString(input), cookie); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	acc, err = a.checkAccount(context.Background(), 1)
	if err != nil || acc.CNYRate == nil || *acc.CNYRate != 7.2 || acc.TodayCNY == nil || *acc.TodayCNY != 12.2 {
		t.Fatal("manual rate overwritten or previous consumption repriced", acc, err)
	}
	input["cny_mode"] = ""
	if w := call(h, "PUT", "/api/accounts/1", jsonString(input), cookie); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	acc, err = a.checkAccount(context.Background(), 1)
	if err != nil || acc.CNYRate != nil || acc.TodayCNY != nil || acc.UsedCNY != nil || *acc.TodayUsed != 4 {
		t.Fatal("disabled rate leaked into new snapshots", acc, err)
	}
}

func TestCNYGatewayAndCoverage(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { chatResponse(w) }))
	defer server.Close()
	input := object{"name": "manual", "kind": "newapi", "base_url": server.URL, "currency": "USD", "auth_mode": "token", "token": "test", "quota_per_unit": 500000, "interval_seconds": 300, "cny_mode": "manual", "enabled": true}
	for _, bad := range []any{nil, 0, -1, 1e12} {
		input["cny_rate"] = bad
		if w := call(h, "POST", "/api/accounts", jsonString(input), cookie); w.Code != 400 {
			t.Fatal("bad rate accepted", bad)
		}
	}
	input["cny_rate"] = 7.2
	if w := call(h, "POST", "/api/accounts", jsonString(input), cookie); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	ch := createChannel(t, h, cookie, "linked", server.URL, "openai")
	if err := a.DB.Model(&ch).Update("account_id", 1).Error; err != nil {
		t.Fatal(err)
	}
	token := createGroup(t, h, cookie, []Channel{ch}, "priority")
	if w := call(h, "POST", "/v1/chat/completions", `{"model":"my-model","messages":[{"role":"user","content":"hello"}]}`, token); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	log := latestRequestForTest(t, a)
	if log.CostMicros != 600 || log.CNYMicros == nil || *log.CNYMicros != 4320 || log.CNYPartial {
		t.Fatal(log)
	}
	input["cny_rate"] = 1
	if w := call(h, "PUT", "/api/accounts/1", jsonString(input), cookie); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	for _, path := range []string{"/api/overview?scope=dashboard", "/api/request-quality?group_by=model", "/api/request-attempt-quality", "/api/request-record-stats"} {
		w := call(h, "GET", path, "", cookie)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"cny_micros":4320`) || !strings.Contains(w.Body.String(), `"cny_known":1`) {
			t.Fatal(path, w.Body.String())
		}
	}
	if w := call(h, "POST", "/v1/chat/completions", `{"model":"my-model","messages":[]}`, token); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if latest := latestRequestForTest(t, a); latest.CNYMicros == nil || *latest.CNYMicros != 600 {
		t.Fatal("account edit did not refresh gateway cached rate", latest)
	}
	var credential struct{ Token string }
	w := call(h, "POST", "/api/widget/credential", "", cookie)
	if json.Unmarshal(w.Body.Bytes(), &credential) != nil {
		t.Fatal(w.Body.String())
	}
	w = call(h, "GET", "/api/widget/overview", "", credential.Token)
	if w.Code != 200 || strings.Count(w.Body.String(), `"cny_micros":4920`) < 4 {
		t.Fatal(w.Body.String())
	}
}

func TestCNYAcrossAttempts(t *testing.T) {
	a := testApp(t)
	log := RequestLog{CostStatus: "estimated", CostMicros: 10}
	trace := a.beginRequestTrace(&log)
	for i, rate := range []*float64{floatPointer(1), floatPointer(7.2), nil} {
		a.traceAttempt(trace, log, 1, uint(i+1), requestRate{CNYRate: rate}, time.Now())
		trace.attemptMetrics(log, time.Time{}, upstreamDiagnostic{})
	}
	attempts := trace.payload().Attempts
	sumAttemptCosts(&log, attempts)
	if log.CostMicros != 30 || log.CNYMicros == nil || *log.CNYMicros != 82 || !log.CNYPartial || log.CostStatus != "estimated" {
		t.Fatal(log)
	}
	sumAttemptCosts(&log, attempts[2:])
	if log.CNYMicros != nil || log.CNYPartial {
		t.Fatal("unknown cost recorded as zero")
	}
	if value := cnyCost(0, floatPointer(7)); value == nil || *value != 0 {
		t.Fatal("free cost lost")
	}
}

func TestCNYLegacyDatabaseUpgrade(t *testing.T) {
	config := Config{DataDir: t.TempDir(), AdminPassword: "test-password-12345", testMode: true}
	if _, err := readOrCreate(filepath.Join(config.DataDir, "master.key"), 32); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(config.DataDir, "ledgergate.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"CREATE TABLE accounts (id integer PRIMARY KEY, currency text, balance real)",
		"INSERT INTO accounts VALUES (1, 'USD', 123)",
		"CREATE TABLE request_days (date text PRIMARY KEY, requests integer, cost_micros integer)",
		"INSERT INTO request_days VALUES ('2026-01-02', 3, 500)",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	a, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var acc Account
	var day RequestDay
	if err := a.DB.First(&acc).Error; err != nil || acc.CNYMode != "" || acc.CNYRate != nil || acc.Balance == nil || *acc.Balance != 123 {
		t.Fatal("account migration", err, acc)
	}
	if err := a.DB.First(&day).Error; err != nil || day.CNYKnown != 0 || day.CostMicros != 500 || day.Requests != 3 {
		t.Fatal("usage migration", err, day)
	}
}
