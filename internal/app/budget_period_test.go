package app

import (
	"fmt"
	"testing"
	"time"
)

func TestBudgetLateSettlementNeverOverwritesCurrentPeriod(t *testing.T) {
	a := testApp(t)
	key := APIKey{Enabled: true, Name: "cross-period", DailyBudgetMicros: intPointer(100), MonthlyBudgetMicros: intPointer(100)}
	if err := a.DB.Create(&key).Error; err != nil {
		t.Fatal(err)
	}
	today := usageDay(time.Now())
	jan := time.Date(today.Year()-1, time.January, 31, 23, 59, 59, 0, today.Location())
	for _, row := range []KeyUsageDay{
		{KeyID: key.ID, Date: jan.Format("2006-01-02"), CostMicros: 85, BudgetCheckPending: true},
		{KeyID: key.ID, Date: jan.Add(time.Minute).Format("2006-01-02"), CostMicros: 60},
		{KeyID: key.ID, Date: today.Format("2006-01-02"), CostMicros: 100},
	} {
		if err := a.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	legacy := GatewayAlertState{Subject: fmt.Sprintf("key:%d:daily", key.ID), Level: 100, Period: today.Format("2006-01-02") + ":100", LastEmitted: today}
	if err := a.DB.Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := a.checkGatewayAlerts(t.Context(), today); err != nil {
			t.Fatal(err)
		}
		if err := a.checkPendingBudgetAlerts(t.Context(), today); err != nil {
			t.Fatal(err)
		}
	}
	for kind, want := range map[string]int64{"gateway_budget_reached": 1, "gateway_budget_near": 2} {
		var got int64
		if err := a.DB.Model(&Alert{}).Where("kind = ?", kind).Count(&got).Error; err != nil || got != want {
			t.Fatalf("%s got %d want %d: %v", kind, got, want, err)
		}
	}
}
