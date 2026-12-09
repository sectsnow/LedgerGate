package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestRateChangeDetails(t *testing.T) {
	before := rateSnapshot{Groups: []upstreamRate{
		{GroupID: "up", Group: "上涨", Multiplier: floatPointer(0.35)},
		{GroupID: "down", Group: "下降", Multiplier: floatPointer(0.9)},
		{GroupID: "removed", Group: "移除", Multiplier: floatPointer(1)},
		{GroupID: "zero", Group: "免费", Multiplier: floatPointer(0)},
		{GroupID: "unknown", Group: "未知"},
	}}
	after := rateSnapshot{Groups: []upstreamRate{
		{GroupID: "up", Group: "上涨", Multiplier: floatPointer(0.4)},
		{GroupID: "down", Group: "下降", Multiplier: floatPointer(0.75)},
		{GroupID: "added", Group: "新增", Multiplier: floatPointer(0)},
		{GroupID: "zero", Group: "免费", Multiplier: floatPointer(0.1)},
		{GroupID: "unknown", Group: "未知", Multiplier: floatPointer(1)},
	}}
	changes := changedRates(jsonString(before), jsonString(after))
	if len(changes) != 5 || changes[0].Kind != "added" || changes[1].Percent == nil || *changes[1].Percent >= -16.6 || changes[2].Kind != "removed" || changes[4].Percent != nil {
		t.Fatalf("incorrect numeric changes: %+v", changes)
	}
	if len(changedRates("", jsonString(after))) != 0 || len(changedRates(`{"legacy":1}`, jsonString(after))) != 0 {
		t.Fatal("initial collection or legacy migration must not invent changes")
	}
	before.Groups[0].Group = "只修改名称"
	if len(changedRates(jsonString(before), jsonString(before))) != 0 {
		t.Fatal("unchanged multipliers must not emit changes")
	}
	item := describeAlert(Alert{Kind: "rates_changed", Detail: rateChangesDetail(changes)})
	if len(item.Changes) != 5 || !strings.Contains(item.Detail, "0.9× → 0.75×") || strings.Contains(item.Detail, `"rate_changes"`) {
		t.Fatal("API and webhook must expose readable details with structured changes")
	}
}

func TestMonitorActivityRecordsEventsDuringNotificationCooldown(t *testing.T) {
	a := testApp(t)
	if err := a.DB.Model(&Setting{}).Where("id = ?", 1).Update("rate_change_percent", 5).Error; err != nil {
		t.Fatal(err)
	}
	channels := []NotificationChannel{
		{Name: "倍率", Type: "webhook", Enabled: true, Events: []string{"rates_changed"}, Retries: 10},
		{Name: "公告", Type: "webhook", Enabled: true, Events: []string{"announcement"}, Retries: 10},
	}
	if err := a.DB.Create(&channels).Error; err != nil {
		t.Fatal(err)
	}
	groups := []string{
		`{"data":{"default":{"ratio":1},"removed-a":{"ratio":0.2},"removed-b":{"ratio":0.3},"removed-c":{"ratio":0.4}}}`,
		`{"data":{"default":{"ratio":1.02},"removed-b":{"ratio":0.3},"removed-c":{"ratio":0.4}}}`,
		`{"data":{"default":{"ratio":1.22},"removed-b":{"ratio":0.3},"removed-c":{"ratio":0.4}}}`,
		`{"data":{"default":{"ratio":1.4}}}`,
	}
	var step atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/user/self":
			fmt.Fprint(w, `{"data":{"quota":1000000,"used_quota":0}}`)
		case "/api/log/self/stat":
			fmt.Fprint(w, `{"data":{"quota":0}}`)
		case "/api/user/self/groups":
			fmt.Fprint(w, groups[min(int(step.Load()), len(groups)-1)])
		case "/api/notice":
			if step.Load() == 3 {
				w.WriteHeader(503)
			} else {
				fmt.Fprintf(w, `{"data":%q}`, fmt.Sprintf("公告 %d", min(step.Load(), 2)))
			}
		default:
			w.WriteHeader(404)
		}
	}))
	defer upstream.Close()
	account := Account{Name: "采集测试", Kind: "newapi", BaseURL: upstream.URL, AuthMode: "token", Token: a.seal("account-token"), QuotaPerUnit: 500000, IntervalSeconds: 300}
	if err := a.DB.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	for index := range 3 {
		step.Store(int32(index))
		if _, err := a.checkAccount(context.Background(), account.ID); err != nil {
			t.Fatal(err)
		}
	}
	step.Store(3)
	checked, err := a.checkAccount(context.Background(), account.ID)
	if err != nil || checked.Status != "ok" || !strings.Contains(checked.Warnings, "公告采集失败") || checked.Announcements != `"公告 2"` {
		t.Fatalf("optional failure lost last usable announcement: %+v %v", checked, err)
	}

	want := []struct {
		delivery string
		groups   []string
	}{
		{"pending", []string{"removed-a"}},
		{"local", []string{"default"}},
		{"pending", []string{"default"}},
		{"pending", []string{"removed-b", "removed-c"}},
		{"cooldown", []string{"default"}},
	}
	var events []Alert
	if err := a.DB.Where("kind = ?", "rates_changed").Order("id").Find(&events).Error; err != nil || len(events) != len(want) {
		t.Fatalf("separate rate changes lost within cooldown: %+v %v", events, err)
	}
	for i, event := range events {
		var ids []string
		for _, change := range describeAlert(event).Changes {
			ids = append(ids, change.GroupID)
		}
		if event.Delivery != want[i].delivery || !slices.Equal(ids, want[i].groups) {
			t.Fatalf("event %d: got %s %v, want %s %v", i, event.Delivery, ids, want[i].delivery, want[i].groups)
		}
		var recipients []uint
		if err := a.DB.Model(&NotificationDelivery{}).Where("alert_id = ?", event.ID).Pluck("channel_id", &recipients).Error; err != nil {
			t.Fatal(err)
		}
		if event.Delivery == "pending" && !slices.Equal(recipients, []uint{channels[0].ID}) ||
			event.Delivery != "pending" && len(recipients) != 0 {
			t.Fatalf("event %d enqueued for the wrong recipients: %v", i, recipients)
		}
	}
	var state AlertState
	if err := a.DB.First(&state, "account_id = ? AND kind = ?", account.ID, "rates_changed").Error; err != nil ||
		!state.LastEmitted.Equal(events[2].CreatedAt) {
		t.Fatalf("cooldown did not start from the last queued rate change: %+v %v", state, err)
	}
	var count int64
	a.DB.Model(&Alert{}).Where("kind = ?", "announcement").Count(&count)
	if count != 2 {
		t.Fatal("announcement changes were suppressed by notification cooldown")
	}
	a.DB.Model(&Alert{}).Where("kind = ?", "monitor_warning").Count(&count)
	if count != 1 {
		t.Fatal("partial collection failure missing from alert history")
	}
	step.Store(4)
	if _, err := a.checkAccount(context.Background(), account.ID); err != nil {
		t.Fatal(err)
	}
	a.DB.Model(&Alert{}).Where("kind = ?", "monitor_warning_recovered").Count(&count)
	if count != 1 {
		t.Fatal("partial collection recovery missing from alert history")
	}
}

func TestCollectionAlertsWaitForRepeatedFailureAndRecoverDeliveredChannels(t *testing.T) {
	a := testApp(t)
	var stage, sentA, sentB, sentC atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/user/self":
			if stage.Load() < 3 {
				w.WriteHeader([]int{502, 503, 504}[stage.Load()])
				return
			}
			fmt.Fprint(w, `{"data":{"quota":1000000,"used_quota":0}}`)
		case "/api/log/self/stat":
			fmt.Fprint(w, `{"data":{"quota":0}}`)
		case "/api/user/self/groups":
			fmt.Fprint(w, `{"data":{"default":{"ratio":1}}}`)
		case "/api/notice":
			fmt.Fprint(w, `{"data":"notice"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	notifications := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			sentA.Add(1)
		case "/b":
			sentB.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/c":
			sentC.Add(1)
		}
	}))
	defer notifications.Close()
	account := Account{Name: "采集告警", Kind: "newapi", BaseURL: upstream.URL, AuthMode: "token", Token: a.seal("token"), QuotaPerUnit: 500000, IntervalSeconds: 300}
	if err := a.DB.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	channels := []NotificationChannel{
		{Name: "已送达", Type: "webhook", Enabled: true, URL: a.seal(notifications.URL + "/a"), Events: []string{"monitor_error", "recovered"}, Retries: 3},
		{Name: "待重试", Type: "webhook", Enabled: true, URL: a.seal(notifications.URL + "/b"), Events: []string{"monitor_error", "recovered"}, Retries: 3},
		{Name: "只订阅恢复", Type: "webhook", Enabled: true, URL: a.seal(notifications.URL + "/c"), Events: []string{"recovered"}, Retries: 3},
	}
	if err := a.DB.Create(&channels).Error; err != nil {
		t.Fatal(err)
	}
	collect := func() *Account {
		t.Helper()
		account, err := a.checkAccount(context.Background(), account.ID)
		if err != nil {
			t.Fatal(err)
		}
		return account
	}
	if checked := collect(); checked.Status != "error" {
		t.Fatal("first collection failure was not recorded", checked.Status)
	}
	var alerts []Alert
	a.DB.Order("id").Find(&alerts)
	if len(alerts) != 1 || alerts[0].Kind != "monitor_error" || alerts[0].Delivery != "local" {
		t.Fatal("first failure should stay local", alerts)
	}
	var deliveries int64
	a.DB.Model(&NotificationDelivery{}).Count(&deliveries)
	if deliveries != 0 {
		t.Fatal("first failure unexpectedly queued notifications", deliveries)
	}
	stage.Store(3)
	if checked := collect(); checked.Status == "error" {
		t.Fatal("single failure did not recover")
	}
	var localRecovery Alert
	if err := a.DB.Where("account_id = ? AND kind = ?", account.ID, "recovered").First(&localRecovery).Error; err != nil || localRecovery.Delivery != "local" {
		t.Fatal("recovery after one failure should stay local", localRecovery, err)
	}
	a.DB.Model(&NotificationDelivery{}).Count(&deliveries)
	if deliveries != 0 || sentA.Load()+sentB.Load()+sentC.Load() != 0 {
		t.Fatal("single failure episode sent a notification", deliveries)
	}
	stage.Store(0)
	collect()
	stage.Store(1)
	collect()
	stage.Store(2)
	collect()
	var confirmed Alert
	if err := a.DB.Where("account_id = ? AND kind = ? AND delivery != ?", account.ID, "monitor_error", "local").First(&confirmed).Error; err != nil || !strings.Contains(confirmed.Detail, "首次失败时间：") || !strings.Contains(confirmed.Detail, "HTTP 504") {
		t.Fatal("confirmed failure did not retain its start time and latest error", confirmed, err)
	}
	a.deliverAlerts(context.Background())
	stage.Store(3)
	if checked := collect(); checked.Status == "error" {
		t.Fatal("successful collection did not recover")
	}
	a.deliverAlerts(context.Background())
	if err := a.DB.First(&confirmed, confirmed.ID).Error; err != nil || confirmed.Delivery != "partial" {
		t.Fatal("pending failure delivery was not cancelled", confirmed, err)
	}
	var recovery NotificationDelivery
	if err := a.DB.Joins("JOIN alerts ON alerts.id = notification_deliveries.alert_id").Where("alerts.kind = ?", "recovered").First(&recovery).Error; err != nil || recovery.ChannelID != channels[0].ID || recovery.Status != "sent" {
		t.Fatal("recovery did not go only to a channel that received the failure", recovery, err)
	}
	if sentA.Load() != 2 || sentB.Load() != 1 || sentC.Load() != 0 {
		t.Fatal("unexpected notification recipients", sentA.Load(), sentB.Load(), sentC.Load())
	}
	var pending int64
	a.DB.Model(&NotificationDelivery{}).Where("status = ?", "pending").Count(&pending)
	if pending != 0 {
		t.Fatal("recovery left a failure retry pending", pending)
	}
}

func TestLegacyCollectionRecoveryUsesOnlyCurrentFailure(t *testing.T) {
	a := testApp(t)
	account := Account{Name: "升级前账户", Status: "error"}
	channel := NotificationChannel{Name: "测试通知", Type: "webhook", Enabled: true, Events: []string{"monitor_error", "recovered"}}
	if err := a.DB.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	sentFailure := func() {
		t.Helper()
		alert := Alert{AccountID: account.ID, Kind: "monitor_error", Delivery: "sent"}
		if err := a.DB.Create(&alert).Error; err != nil {
			t.Fatal(err)
		}
		delivery := NotificationDelivery{AlertID: &alert.ID, ChannelID: channel.ID, Status: "sent"}
		if err := a.DB.Create(&delivery).Error; err != nil {
			t.Fatal(err)
		}
	}
	sentFailure()
	priorRecovery := Alert{AccountID: account.ID, Kind: "recovered", Delivery: "sent"}
	if err := a.DB.Create(&priorRecovery).Error; err != nil {
		t.Fatal(err)
	}
	recoverAccount := func(want string) {
		t.Helper()
		checked := account
		checked.Status = "ok"
		if err := a.DB.Transaction(func(tx *gorm.DB) error {
			return recordCollectionAlert(tx, &checked, account, time.Now())
		}); err != nil {
			t.Fatal(err)
		}
		var recovery Alert
		if err := a.DB.Where("account_id = ? AND kind = ?", account.ID, "recovered").Order("id DESC").First(&recovery).Error; err != nil || recovery.Delivery != want {
			t.Fatal("unexpected recovery delivery", recovery.Delivery, want, err)
		}
	}
	recoverAccount("local")
	sentFailure()
	recoverAccount("pending")
}

func TestAnnouncementPaginationAndSemanticChanges(t *testing.T) {
	a := testApp(t)
	var failPage atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "2" {
			if failPage.Load() {
				w.WriteHeader(503)
				return
			}
			fmt.Fprint(w, `{"data":{"items":[{"id":3,"title":"第三条","content":"完整正文"}],"total":3}}`)
		} else {
			fmt.Fprint(w, `{"data":{"items":[{"id":1,"title":"第一条","content":"正文"},{"id":2,"title":"第二条","content":"正文"}],"total":3}}`)
		}
	}))
	defer upstream.Close()
	account := Account{ID: 7, Kind: "sub2api", BaseURL: upstream.URL}
	raw, err := a.fetchAccountAnnouncements(context.Background(), &account)
	if err != nil {
		t.Fatal(err)
	}
	account.Announcements = raw
	items, err := parseAnnouncements(account)
	if err != nil || len(items) != 3 || items[2].Title != "第三条" {
		t.Fatal("announcement pagination lost items")
	}
	failPage.Store(true)
	if _, err := a.fetchAccountAnnouncements(context.Background(), &account); err == nil {
		t.Fatal("partial page must fail instead of replacing the last complete snapshot")
	}
	account.Announcements = `[{"id":1,"title":"公告","content":"正文","read_at":null},{"id":2,"title":"另一个","content":"文本"}]`
	signature := announcementSignature(account)
	account.Announcements = `[{"id":2,"title":"另一个","content":"文本"},{"id":1,"title":"公告","content":"正文","read_at":"2026-11-22T00:00:00Z"}]`
	if announcementSignature(account) != signature {
		t.Fatal("read status or list order caused a false announcement event")
	}
	account.Announcements = strings.Replace(account.Announcements, "正文", "新正文", 1)
	if announcementSignature(account) == signature {
		t.Fatal("changed content did not produce an announcement event")
	}
}

func TestActivityAPIPaginationAndFilters(t *testing.T) {
	a := testApp(t)
	alerts := make([]Alert, 205)
	for index := range alerts {
		alerts[index] = Alert{AccountID: 1, Kind: "monitor_error", Title: fmt.Sprintf("账户故障 %03d", index), Detail: "接口失败", Delivery: "local"}
	}
	alerts[0].Delivery = "failed"
	alerts[204] = Alert{AccountID: 2, Kind: "rates_changed", Title: "第二账户 · 倍率", Detail: rateChangesDetail([]rateChange{{GroupID: "claude", Group: "Claude 分组", Before: floatPointer(0.3), After: floatPointer(0.2), Kind: "changed"}}), Delivery: "pending"}
	if err := a.DB.CreateInBatches(&alerts, 100).Error; err != nil {
		t.Fatal(err)
	}
	h := a.Router()
	if call(h, "GET", "/api/alerts?page=1", "", "").Code != 401 || call(h, "GET", "/api/announcements", "", "").Code != 401 {
		t.Fatal("activity API exposed without administrator login")
	}
	cookie := loginForTest(t, h)
	for _, test := range []struct {
		query string
		total int64
		count int
	}{
		{"page=1&page_size=100", 205, 100},
		{"page=3&page_size=100", 205, 5},
		{"page=1&kind=rates_changed&account_id=2&q=Claude", 1, 1},
		{"page=1&account_id=1", 204, 50},
	} {
		response := call(h, "GET", "/api/alerts?"+test.query, "", cookie)
		var result struct {
			Items   []activityAlert `json:"items"`
			Total   int64           `json:"total"`
			Pending int64           `json:"pending"`
		}
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Total != test.total || len(result.Items) != test.count || result.Pending != 2 {
			t.Fatalf("incomplete history %s: %s", test.query, response.Body.String())
		}
	}
	var legacy []activityAlert
	if response := call(h, "GET", "/api/alerts", "", cookie); response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &legacy) != nil || len(legacy) != 100 || len(legacy[0].Changes) != 1 {
		t.Fatal("legacy alert list or structured details changed incompatibly")
	}
	for _, query := range []string{"page=0", "page_size=201", "account_id=bad", "q=" + strings.Repeat("x", 201)} {
		if call(h, "GET", "/api/alerts?"+query, "", cookie).Code != 400 || call(h, "GET", "/api/announcements?"+query, "", cookie).Code != 400 {
			t.Fatalf("invalid activity query accepted: %s", query)
		}
	}
	checked := time.Now()
	accounts := []Account{
		{Name: "Sub2API", Kind: "sub2api", Status: "ok", CheckedAt: &checked, Announcements: `[{"id":2,"title":"最新通知","content":"完整公告","notify_mode":"popup","created_at":"2026-11-22T01:00:00+08:00"},{"id":1,"title":"先前公告","content":"第一条","created_at":"2026-11-20T01:00:00+08:00"}]`},
		{Name: "NewAPI", Kind: "newapi", Status: "ok", CheckedAt: &checked, Announcements: `"<p>站点通知</p>"`},
		{Name: "暂不可用", Kind: "sub2api", Warnings: "公告采集失败", Announcements: `[{"id":1,"title":"上次公告","content":"缓存正文"}]`},
	}
	if err := a.DB.Create(&accounts).Error; err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		query string
		total int
		count int
	}{
		{"page=1&page_size=2", 4, 2},
		{"page=2&page_size=2", 4, 2},
		{"account_id=1&q=最新", 1, 1},
		{"account_id=2", 1, 1},
	} {
		response := call(h, "GET", "/api/announcements?"+test.query, "", cookie)
		var result struct {
			Items []announcement `json:"items"`
			Total int            `json:"total"`
		}
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Total != test.total || len(result.Items) != test.count {
			t.Fatalf("incomplete announcements %s: %s", test.query, response.Body.String())
		}
		if test.query == "account_id=2" && result.Items[0].PublishedAt != nil {
			t.Fatal("missing upstream publication time was fabricated")
		}
	}
}

func TestInvalidAnnouncementCollectionKeepsSnapshot(t *testing.T) {
	a := testApp(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[true]}`)
	}))
	defer upstream.Close()
	for _, kind := range []string{"newapi", "sub2api"} {
		account := Account{Kind: kind, BaseURL: upstream.URL, Announcements: `"上次完整公告"`}
		if _, err := a.fetchAccountAnnouncements(context.Background(), &account); err == nil || account.Announcements != `"上次完整公告"` {
			t.Fatal("invalid announcement response replaced the last usable snapshot")
		}
	}
}
