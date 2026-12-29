package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type overviewQueries struct {
	logger.Interface
	queries []string
}

func (probe *overviewQueries) Trace(_ context.Context, _ time.Time, query func() (string, int64), _ error) {
	sql, _ := query()
	probe.queries = append(probe.queries, sql)
}

func TestLightweightOverviewSkipsHistory(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	if err := a.DB.Create(&Account{Name: "sample", Currency: "USD"}).Error; err != nil {
		t.Fatal(err)
	}
	probe := &overviewQueries{Interface: logger.Default}
	a.DB = a.DB.Session(&gorm.Session{Logger: probe})
	for _, check := range []struct {
		suffix  string
		queries int
		allDays bool
		history bool
	}{
		{"", 6, true, true},
		{"?scope=dashboard", 4, false, false},
		{"?scope=analytics", 4, true, false},
	} {
		probe.queries = nil
		w := call(h, "GET", "/api/overview"+check.suffix, "", cookie)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var overview struct {
			Accounts []AccountSummary `json:"account_summaries"`
			Activity []RequestDay     `json:"activity"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &overview); err != nil {
			t.Fatal(err)
		}
		queries := strings.Join(probe.queries, "\n")
		if len(probe.queries) != check.queries || strings.Contains(queries, "FROM snapshots") != check.history || (len(overview.Activity) == 365) != check.allDays {
			t.Fatalf("scope %q database work unexpected: %d queries, %d days\n%s", check.suffix, len(probe.queries), len(overview.Activity), queries)
		}
	}
}

func TestAccountFinanceCoversDatesCurrencyAndAttempts(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	accounts := []Account{{Name: "dollar", Currency: "USD", Balance: floatPointer(55)}, {Name: "yuan", Currency: "CNY", Balance: floatPointer(300)}}
	if err := a.DB.Create(&accounts).Error; err != nil {
		t.Fatal(err)
	}
	today := usageDay(time.Now())
	for _, account := range accounts {
		for offset := range 8 {
			date := today.AddDate(0, 0, -offset)
			row := Snapshot{AccountID: account.ID, TodayUsed: floatPointer(5), TodayDate: date.Format("2006-01-02"), Status: "ok", Currency: account.Currency, CreatedAt: date}
			if account.Currency == "USD" && offset <= 5 {
				row.TodayCNY = floatPointer(10)
			}
			if err := a.DB.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
		}
		row := RequestAttemptHour{Hour: today.Add(-5 * time.Hour).Unix(), GroupID: 1, ChannelID: 1, AccountID: account.ID, Currency: account.Currency, Attempts: 5, KnownCosts: 4, CostMicros: 10_000_000}
		if account.Currency == "USD" {
			row.CNYKnown, row.CNYMicros = 2, 9_000_000
		}
		if err := a.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	w := call(h, "GET", "/api/account-finance?days=7", "", cookie)
	var response struct{ Items []financeAccount }
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || len(response.Items) != 2 {
		t.Fatal(w.Code, w.Body.String(), err)
	}
	usd, cny := response.Items[0], response.Items[1]
	if usd.ForecastSamples != 7 || usd.ActualDays != 7 || usd.AverageDaily == nil || *usd.AverageDaily != 5 || usd.RemainingDays == nil || *usd.RemainingDays != 11 || usd.Actual == nil || *usd.Actual != 35 || usd.Difference == nil || *usd.Difference != 25 || usd.KnownCosts != 4 || usd.Attempts != 5 {
		t.Fatalf("incorrect forecast or reconciliation: %+v", usd)
	}
	if usd.ActualCNY == nil || *usd.ActualCNY != 50 || usd.CNYDays != 5 || usd.CNYKnown != 2 || usd.CNYMicros != 9_000_000 || cny.ActualCNY != nil {
		t.Fatalf("conversion coverage lost: %+v", response.Items)
	}
	if cny.Difference != nil || cny.Actual == nil || *cny.Actual != 35 || cny.EstimatedMicros != 10_000_000 {
		t.Fatalf("mixed currencies in reconciliation: %+v", cny)
	}
}
