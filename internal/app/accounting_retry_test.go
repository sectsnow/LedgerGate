package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestAccountingRetryIsPrivateIdempotentAndVisible(t *testing.T) {
	a := testApp(t)
	key := APIKey{Name: "retry key", Enabled: true}
	if err := a.DB.Create(&key).Error; err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	log := RequestLog{RequestID: "req_retry_test", KeyID: key.ID, KeyName: "private-key-label", Model: "private-model", Status: 200,
		CostMicros: 25, CostStatus: "estimated", InputTokens: 3, UsageRecorded: true, MetricsVersion: 2, CreatedAt: started,
		Error: "private request secret", CostWarning: "private warning secret", UsageWarning: "private upstream note"}
	trace := a.beginRequestTrace(&log)
	a.traceAttempt(trace, log, 1, 1, requestRate{Currency: "USD", CNYRate: floatPointer(7.2)}, started)
	trace.attemptMetrics(log, time.Time{}, upstreamDiagnostic{})
	trace.setRequest(log, object{"prompt": "private body secret", "api_key": "private credential"})
	trace.appendResponse([]byte(`{"output":"private response secret"}`))
	failed := true
	name := "test:accounting_retry_fail_request_day"
	if err := a.DB.Callback().Create().Before("gorm:create").Register(name, func(tx *gorm.DB) {
		if failed && tx.Statement.Table == "request_days" {
			tx.AddError(errors.New("injected request day failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.finishRequestTrace(trace, &log); err == nil {
		t.Fatal("expected core accounting write to fail")
	}
	var retry AccountingRetry
	if err := a.DB.First(&retry, "request_id = ?", log.RequestID).Error; err != nil {
		t.Fatal("failed accounting was not persisted for retry", err)
	}
	for _, private := range []string{"private body secret", "private response secret", "private credential", "private request secret", "private warning secret", "private upstream note"} {
		if strings.Contains(retry.Payload, private) {
			t.Fatalf("retry payload leaked %q", private)
		}
	}
	if a.accounting.Usage == nil || a.accounting.Usage.Pending != 1 {
		t.Fatal("failed accounting was not left visible", a.accounting.Usage)
	}
	failed = false
	if err := a.DB.Callback().Create().Remove(name); err != nil {
		t.Fatal(err)
	}
	dataDir := a.dataDir
	reopened, err := Open(Config{DataDir: dataDir, AdminPassword: "test-password-12345"})
	if err != nil {
		t.Fatal("a fresh app could not reopen pending accounting", err)
	}
	t.Cleanup(func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	})
	a = reopened
	if err := a.retryAccounting(context.Background()); err != nil {
		t.Fatal("retry failed", err)
	}
	if err := a.retryAccounting(context.Background()); err != nil {
		t.Fatal("second retry failed", err)
	}
	var day RequestDay
	if err := a.DB.First(&day, "date = ?", usageDay(started).Format("2006-01-02")).Error; err != nil || day.Requests != 1 || day.CostMicros != 25 || day.CNYKnown != 1 || day.CNYMicros != 180 {
		t.Fatal("usage was missing or counted more than once", day, err)
	}
	var attempt RequestAttemptHour
	if err := a.DB.First(&attempt).Error; err != nil || attempt.CNYKnown != 1 || attempt.CNYMicros != 180 {
		t.Fatal("retry lost the attempt cost", attempt, err)
	}
	var keyUsageRow KeyUsageDay
	if err := a.DB.First(&keyUsageRow, "key_id = ?", key.ID).Error; err != nil || keyUsageRow.Requests != 1 || keyUsageRow.CostMicros != 25 {
		t.Fatal("key budget usage was missing or duplicated", keyUsageRow, err)
	}
	var pending, receipts int64
	a.DB.Model(&AccountingRetry{}).Count(&pending)
	a.DB.Model(&AccountingReceipt{}).Count(&receipts)
	if pending != 0 || receipts != 1 {
		t.Fatal("retry completion state incorrect", pending, receipts)
	}
}

func TestBudgetAlertsCoverClosedStartPeriods(t *testing.T) {
	a := testApp(t)
	today := usageDay(time.Now())
	lastMonth := today.AddDate(0, 0, -today.Day())
	started := time.Date(lastMonth.Year(), lastMonth.Month(), 15, 12, 0, 0, 0, lastMonth.Location())
	key := APIKey{Name: "long request", Enabled: true, DailyBudgetMicros: intPointer(100), MonthlyBudgetMicros: intPointer(100)}
	if err := a.DB.Create(&key).Error; err != nil {
		t.Fatal(err)
	}
	log := RequestLog{RequestID: "req_long_period", KeyID: key.ID, CreatedAt: started, CostMicros: 100, CostStatus: "estimated"}
	if err := a.commitCoreAccounting(t.Context(), &log, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.checkPendingBudgetAlerts(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	var daily, monthly int64
	a.DB.Model(&Alert{}).Where("kind = ? AND title LIKE ?", "gateway_budget_reached", "%每日%").Count(&daily)
	a.DB.Model(&Alert{}).Where("kind = ? AND title LIKE ?", "gateway_budget_reached", "%每月%").Count(&monthly)
	if daily != 1 || monthly != 1 {
		t.Fatal("closed request start periods were not alerted", daily, monthly)
	}
	if err := a.checkPendingBudgetAlerts(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	a.DB.Model(&Alert{}).Where("kind = ? AND title LIKE ?", "gateway_budget_reached", "%每日%").Count(&daily)
	a.DB.Model(&Alert{}).Where("kind = ? AND title LIKE ?", "gateway_budget_reached", "%每月%").Count(&monthly)
	if daily != 1 || monthly != 1 {
		t.Fatal("closed-period budget alerts were duplicated", daily, monthly)
	}
}

func TestPendingClosedPeriodBudgetAlertRetriesAfterWriteFailure(t *testing.T) {
	a := testApp(t)
	key := APIKey{Name: "pending alert", Enabled: true, DailyBudgetMicros: intPointer(100)}
	if err := a.DB.Create(&key).Error; err != nil {
		t.Fatal(err)
	}
	started := usageDay(time.Now()).AddDate(0, 0, -1)
	yesterday := started.Format("2006-01-02")
	log := RequestLog{RequestID: "req_failed_budget_alert", KeyID: key.ID, CreatedAt: started, CostMicros: 100, CostStatus: "estimated"}
	if err := a.enqueueAccountingRetry(log, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.retryAccounting(t.Context()); err != nil {
		t.Fatal(err)
	}
	failed := true
	name := "test:pending_budget_alert_write_failure"
	if err := a.DB.Callback().Create().Before("gorm:create").Register(name, func(tx *gorm.DB) {
		if failed && tx.Statement.Table == "alerts" {
			tx.AddError(errors.New("injected alert write failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.checkPendingBudgetAlerts(t.Context(), time.Now()); err == nil {
		t.Fatal("alert write failure was not returned")
	}
	var pending KeyUsageDay
	if err := a.DB.First(&pending, "key_id = ? AND date = ?", key.ID, yesterday).Error; err != nil || !pending.BudgetCheckPending {
		t.Fatal("failed alert was not kept pending", pending, err)
	}
	failed = false
	if err := a.DB.Callback().Create().Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := a.checkPendingBudgetAlerts(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := a.DB.First(&pending, "key_id = ? AND date = ?", key.ID, yesterday).Error; err != nil || pending.BudgetCheckPending {
		t.Fatal("successful alert was not acknowledged", pending, err)
	}
	var alerts int64
	if err := a.DB.Model(&Alert{}).Where("kind = ?", "gateway_budget_reached").Count(&alerts).Error; err != nil || alerts != 1 {
		t.Fatal("budget alert missing or duplicated", alerts, err)
	}
}

func TestAccountingRetryFailureDoesNotBlockLaterItems(t *testing.T) {
	a := testApp(t)
	started := time.Now()
	log := RequestLog{RequestID: "req_after_poison", Status: 200, CostStatus: "estimated", CostMicros: 9, CreatedAt: started}
	if err := a.DB.Create(&AccountingRetry{RequestID: "bad_retry", Payload: "{", CreatedAt: started.Add(-time.Minute)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.enqueueAccountingRetry(log, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.retryAccounting(context.Background()); err == nil {
		t.Fatal("invalid retry payload was not reported")
	}
	var day RequestDay
	if err := a.DB.First(&day, "date = ?", usageDay(started).Format("2006-01-02")).Error; err != nil || day.Requests != 1 || day.CostMicros != 9 {
		t.Fatal("an earlier retry failure blocked valid accounting", day, err)
	}
	var pending int64
	a.DB.Model(&AccountingRetry{}).Count(&pending)
	if pending != 1 {
		t.Fatal("failed retry was not retained for a later attempt", pending)
	}
}
