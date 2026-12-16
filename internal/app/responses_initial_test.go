package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// 真实客户端常在首轮不提供会话标识，随后仅通过上一轮响应编号续接。
func TestResponsesPlainFirstTurnAndChannelChange(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	var calls, unexpected atomic.Int32
	original := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := calls.Add(1)
		fmt.Fprintf(w, `{"id":"resp_turn_%d","object":"response","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`, id)
	}))
	defer original.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unexpected.Add(1)
		http.Error(w, "wrong channel", 400)
	}))
	defer other.Close()
	channels := []Channel{createChannel(t, h, cookie, "primary", original.URL, "responses"), createChannel(t, h, cookie, "other", other.URL, "responses")}
	token := createGroup(t, h, cookie, channels, "weighted")
	if got := call(h, "POST", "/v1/responses", `{"model":"my-model","input":"first"}`, token); got.Code != 200 {
		t.Fatal(got.Code, got.Body.String())
	}
	if got := call(h, "POST", "/v1/responses", `{"model":"my-model","input":"x","conversation":"conv_unknown"}`, token); got.Code != 409 {
		t.Fatalf("unknown conversation was forwarded: %d", got.Code)
	}
	var group Group
	if err := a.DB.Preload("Routes").First(&group).Error; err != nil {
		t.Fatal(err)
	}
	a.weights[group.Routes[1].ID] = 100
	next := `{"model":"my-model","input":"second","previous_response_id":"resp_turn_1"}`
	if got := call(h, "POST", "/v1/responses", next, token); got.Code != 200 {
		t.Fatal(got.Code, got.Body.String())
	}
	if err := a.DB.Model(&channels[0]).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if got := call(h, "POST", "/v1/responses", next, token); got.Code != 409 {
		t.Fatal(got.Code, got.Body.String())
	}
	if unexpected.Load() != 0 || calls.Load() != 2 {
		t.Fatal("unexpected upstream", unexpected.Load(), calls.Load())
	}
}

func TestResponsesRouteRequiresKnownOwnerEvenWithSingleRoute(t *testing.T) {
	a := testApp(t)
	now := time.Now()
	item := candidate{Channel: Channel{ID: 1, Protocol: "responses"}, Route: Route{ChannelID: 1, Model: "model"}}
	group := Group{Name: "model-a", Routes: []Route{item.Route}}
	input := responsesRouteInput{PreviousID: "resp_collision"}
	resolve := func(keyID uint, want error) {
		t.Helper()
		owner, err := lookupResponsesRoute(a.DB, keyID, group.Name, input, now)
		if err != want || (err == nil && (owner == nil || owner.ChannelID != 1)) {
			t.Fatalf("unexpected route: owner=%+v err=%v want=%v", owner, err, want)
		}
	}
	resolve(1, errResponsesRouteUnknown)
	save := func(at time.Time) {
		t.Helper()
		if err := saveResponsesRoute(a.DB, 1, group.Name, responsesRouteInput{}, completion{ID: input.PreviousID}, item, "responses", at); err != nil {
			t.Fatal(err)
		}
	}
	save(now.Add(-25 * time.Hour))
	resolve(1, errResponsesRouteUnknown)
	if err := a.DB.Where("expires_at < ?", now).Delete(&responsesRoute{}).Error; err != nil {
		t.Fatal(err)
	}
	resolve(1, errResponsesRouteUnknown)
	save(now)
	resolve(1, nil)
	resolve(2, errResponsesRouteUnknown)
	item.Channel.ID = 2
	save(now)
	resolve(1, errResponsesRouteChanged)
	item.Channel.ID = 1
	save(now)
	resolve(1, errResponsesRouteChanged)
}
