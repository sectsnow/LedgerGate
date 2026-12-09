package app

import (
	"context"
	"testing"
	"time"
)

func TestGatewayBudgetAndRoutingAlerts(t *testing.T) {
	a := testApp(t)
	now := usageDay(time.Now()).Add(12 * time.Hour)
	key := APIKey{Name: "monthly boundary", Enabled: true, DailyBudgetMicros: intPointer(100), MonthlyBudgetMicros: intPointer(100), UsedMicros: 80}
	channel := Channel{Name: "primary", Enabled: true}
	if err := a.DB.Create(&key).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	group := Group{Name: "example", Strategy: "priority", Routes: []Route{{ChannelID: channel.ID, Model: "example", Weight: 1}}}
	if err := a.DB.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	day := KeyUsageDay{KeyID: key.ID, Date: usageDay(now).Format("2006-01-02"), CostMicros: 80}
	if err := a.DB.Create(&day).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Create(&NotificationChannel{Name: "all events", Type: "webhook", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Create(&NotificationChannel{Name: "account only", Type: "webhook", Enabled: true, Accounts: []uint{42}}).Error; err != nil {
		t.Fatal(err)
	}
	assertAlerts := func(kind string, want int64) {
		t.Helper()
		var got, deliveries int64
		if err := a.DB.Model(&Alert{}).Where("kind = ?", kind).Count(&got).Error; err != nil || got != want {
			t.Fatalf("alert %s: got %d want %d: %v", kind, got, want, err)
		}
		ids := a.DB.Model(&Alert{}).Select("id").Where("kind = ?", kind)
		if err := a.DB.Model(&NotificationDelivery{}).Where("alert_id IN (?)", ids).Count(&deliveries).Error; err != nil || deliveries != got {
			t.Fatalf("notification subscription mismatch for %s: %d %v", kind, deliveries, err)
		}
	}
	poll := func(checkTime time.Time) {
		t.Helper()
		if err := a.checkGatewayAlerts(context.Background(), checkTime); err != nil {
			t.Fatal(err)
		}
	}
	a.health[channel.ID] = channelState{Until: now.Add(5 * time.Minute)}
	poll(now)
	assertAlerts("gateway_budget_near", 2)
	assertAlerts("model_unavailable", 0)
	poll(now.Add(time.Minute))
	assertAlerts("gateway_budget_near", 2)
	assertAlerts("model_unavailable", 1)
	delete(a.health, channel.ID)
	poll(now.Add(2 * time.Minute))
	assertAlerts("model_recovered", 0)
	a.lastGroupSuccess = map[uint]time.Time{group.ID: now.Add(2 * time.Minute)}
	poll(now.Add(3 * time.Minute))
	assertAlerts("model_recovered", 1)
	if err := a.DB.Model(&day).Update("cost_micros", 100).Error; err != nil {
		t.Fatal(err)
	}
	poll(now.Add(4 * time.Minute))
	assertAlerts("gateway_budget_reached", 2)
	newDay := time.Date(now.Year(), now.Month()+1, 1, 12, 0, 0, 0, now.Location())
	next := KeyUsageDay{KeyID: key.ID, Date: newDay.Format("2006-01-02"), CostMicros: 80}
	if err := a.DB.Create(&next).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Model(&channel).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	poll(newDay)
	poll(newDay.Add(time.Minute))
	assertAlerts("gateway_budget_near", 4)
	assertAlerts("model_unavailable", 1)
	a.noteGatewaySuccess(group, candidate{Channel: channel}, true)
	a.noteGatewaySuccess(group, candidate{Channel: channel}, true)
	assertAlerts("channel_recovered", 1)
}
