package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRoutingPreviewIsolated(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	key := APIKey{Enabled: true, Name: "preview", RequestsPerMinute: 1, AllowedModels: []string{"demo"}, IPMode: "allow", IPRanges: []string{"192.0.2.1"}}
	channels := []Channel{{Enabled: true, Name: "A", Protocol: "openai"}, {Enabled: true, Name: "B", Protocol: "responses"}, {Enabled: false, Name: "paused", Protocol: "openai"}}
	if err := a.DB.Create(&channels).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Create(&key).Error; err != nil {
		t.Fatal(err)
	}
	group := Group{Name: "demo", Strategy: "weighted"}
	for i, ch := range channels {
		group.Routes = append(group.Routes, Route{Model: "vendor", Weight: i + 1, ChannelID: ch.ID})
	}
	if err := a.DB.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	input := func(ip, protocol string) string {
		return fmt.Sprintf(`{"group_id":%d,"key_id":%d,"protocol":%q,"client_ip":%q}`, group.ID, key.ID, protocol, ip)
	}
	run := func(ip, protocol string, want uint, reason string) {
		t.Helper()
		w := call(h, "POST", "/api/groups/preview", input(ip, protocol), cookie)
		var result struct {
			Selected uint
			Members  []previewMember
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || result.Selected != want || !strings.Contains(w.Body.String(), reason) {
			t.Fatal(w.Code, w.Body.String(), err)
		}
	}
	run("192.0.2.2", "responses", 0, "不符合")
	run("192.0.2.1", "gemini", 0, "协议不兼容")
	for range 3 {
		run("192.0.2.1", "responses", group.Routes[1].ID, "已停用")
	}
	if len(a.weights) != 0 || len(a.keyTraffic) != 0 || len(a.rejections) != 0 || len(a.health) != 0 {
		t.Fatal("preview changed live state")
	}
	a.health[channels[1].ID] = channelState{Until: time.Now().Add(time.Minute)}
	run("192.0.2.1", "responses", group.Routes[0].ID, "冷却中")
	if err := a.DB.Model(&group).Update("strategy", "priority").Error; err != nil {
		t.Fatal(err)
	}
	a.health[channels[0].ID] = channelState{Until: time.Now().Add(-time.Minute)}
	run("192.0.2.1", "responses", group.Routes[0].ID, "恢复探测")
	if a.health[channels[0].ID].Probing || len(a.groupRouting) != 0 {
		t.Fatal("preview consumed probe")
	}
	a.keyTraffic = map[uint]*keyTraffic{key.ID: {Accepted: []time.Time{time.Now()}}}
	run("192.0.2.1", "responses", 0, "每分钟")
	if w := call(h, "POST", "/api/groups/preview", input("192.0.2.1", "responses"), ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestGatewayRejectionIsolation(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	key := APIKey{Enabled: true, Digest: digest("never-log-token"), Name: "testing", DailyBudgetMicros: intPointer(0)}
	if err := a.DB.Create(&key).Error; err != nil {
		t.Fatal(err)
	}
	for range rejectionLimit + 1 {
		if w := call(h, "POST", "/v1/responses", "never-log-body", ""); w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
	w := call(h, "POST", "/v1beta/models/never-log-url:generateContent?key=never-log-token", "never-log-body", "")
	if w.Code != 429 || w.Header().Get("X-Request-ID") == "" || w.Header().Get("Retry-After") == "" {
		t.Fatal(w.Code, w.Body.String())
	}
	id := w.Header().Get("X-Request-ID")
	if w = call(h, "GET", "/api/gateway-rejections", "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w = call(h, "GET", "/api/gateway-rejections", "", cookie)
	var rows []gatewayRejection
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || w.Code != 200 || len(rows) != rejectionLimit || rows[0].KeyName != key.Name || rows[0].RequestID != id || !strings.Contains(rows[0].Reason, "今日预算") || strings.Contains(w.Body.String(), "never-log") {
		t.Fatal("unexpected rejection data", err, w.Code, len(rows))
	}
	if logs, _ := a.requestSummaries(); len(logs) != 0 {
		t.Fatal("rejection entered request cache")
	}
	for _, m := range []any{&RequestSummary{}, &KeyUsageDay{}, &RequestDay{}} {
		var n int64
		if err := a.DB.Model(m).Count(&n).Error; err != nil || n != 0 {
			t.Fatal(n, err)
		}
	}
}

func TestSummaryExactRequestID(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	id := "req_0123456789Abcdef_-XY"
	for i, rid := range []string{id, "req_other"} {
		row := RequestSummary{ID: uint(i + 1), RequestID: rid, Model: "echo-" + id, CreatedAt: time.Now(), Data: `{"request":{"model":"test"}}`}
		if err := a.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for q, want := range map[string]int{id: 1, "req_0123456": 2, strings.ToLower(id): 0} {
		w := call(h, "GET", "/api/request-summaries?q="+q, "", cookie)
		var result struct{ Total int }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || result.Total != want {
			t.Fatal(q, w.Body.String(), err)
		}
	}
}
