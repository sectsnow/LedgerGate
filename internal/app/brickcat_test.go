package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestBrickCatAccountCredentials(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	input := accountInput{Name: "积木猫", Kind: "aibrickcat", BaseURL: "https://aibrickcat.com", AuthMode: "token", Token: "uak_test_personal", Currency: "USD", QuotaPerUnit: 500000, IntervalSeconds: 300}
	for _, change := range []func(*accountInput){
		func(v *accountInput) { v.Token = "" },
		func(v *accountInput) { v.Token = "sk-inference" },
		func(v *accountInput) { v.Token = "uak_***" },
		func(v *accountInput) { v.AuthMode, v.Username, v.Password = "password", "example", "example" },
		func(v *accountInput) { v.RefreshToken = "refresh" },
		func(v *accountInput) { v.CNYMode, v.PaymentCurrency = new("auto"), "CNY" },
	} {
		bad := input
		change(&bad)
		if w := call(h, "POST", "/api/accounts", jsonString(bad), cookie); w.Code != 400 {
			t.Fatal("invalid personal key configuration accepted")
		}
	}
	if w := call(h, "POST", "/api/accounts", jsonString(input), cookie); w.Code != 200 || strings.Contains(w.Body.String(), input.Token) {
		t.Fatal("account creation failed or exposed the personal key")
	}
	input.Name, input.Token = "上游", ""
	if w := call(h, "PUT", "/api/accounts/1", jsonString(input), cookie); w.Code != 200 {
		t.Fatal(w.Code)
	}
	assertStoredTokens(t, a, 1, "uak_test_personal", "")
	if w := call(h, "GET", "/api/accounts", "", cookie); w.Code != 200 || strings.Contains(w.Body.String(), "uak_") {
		t.Fatal("personal key exposed in accounts")
	}
	input.BaseURL = "https://other.invalid"
	if w := call(h, "PUT", "/api/accounts/1", jsonString(input), cookie); w.Code != 400 {
		t.Fatal("personal key reused for a different site")
	}
	_, redacted := exportTransferForTest(t, a, []string{"accounts"}, false)
	if len(redacted.Accounts) != 1 || redacted.Accounts[0].Credentials.Token != "" {
		t.Fatal("unexpected credential in redacted export")
	}
	raw, doc := exportTransferForTest(t, a, []string{"accounts"}, true)
	doc.Accounts[0].Credentials.Cookie = "session=example"
	if doc.validate() == nil {
		t.Fatal("unexpected session accepted in imported account")
	}
	target := testApp(t)
	h = target.Router()
	cookie = loginForTest(t, h)
	preview := transferPreviewForTest(t, h, cookie, raw, nil)
	if w := transferUploadForTest(t, h, cookie, "/api/data-transfer/import", raw, transferTestPassword, preview.Selected, preview.Token); w.Code != 200 {
		t.Fatal(w.Code)
	}
	assertStoredTokens(t, target, 1, "uak_test_personal", "")
}

func TestBrickCatCollectionAndImport(t *testing.T) {
	a := testApp(t)
	var revoked atomic.Bool
	var pages atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			if r.Header.Get("Authorization") != "Bearer sk-first" {
				t.Error("forwarding must use the selected inference key")
			}
			chatResponse(w)
			return
		}
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer uak_test_readonly" || r.Header.Get("Cookie") != "" || r.Header.Get("New-Api-User") != "" {
			t.Error("unexpected personal key request")
		}
		switch r.URL.Path {
		case "/api/v1/auth/me":
			if revoked.Load() {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"code":0,"data":{"balance":12.5,"total_used":3}}`)
		case "/api/v1/usage/dashboard/stats":
			w.WriteHeader(403)
		case "/api/v1/announcements":
			w.WriteHeader(404)
		case "/api/v1/subscriptions/progress":
			w.WriteHeader(401)
		case "/api/v1/groups/available":
			fmt.Fprint(w, `{"data":[{"id":7,"name":"默认","rate_multiplier":0.5}]}`)
		case "/api/v1/groups/rates":
			fmt.Fprint(w, `{"data":{"7":0.25}}`)
		case "/api/v1/keys":
			pages.Add(1)
			switch r.URL.Query().Get("page") {
			case "1":
				fmt.Fprint(w, `{"data":{"total":5,"items":[{"id":11,"name":"主力","group_id":7,"group":{"name":"默认"},"status":"active","key":"sk-first"},{"id":12,"name":"备用","group_id":7,"status":"active","key_masked":"sk-m****ed"}]}}`)
			case "2":
				fmt.Fprint(w, `{"data":{"total":5,"items":[{"id":13,"name":"停用","status":"inactive"},{"id":14,"name":"详情","group_id":7,"status":"active"},{"id":15,"name":"错误类型","status":"active","key":"uak_test_readonly"}]}}`)
			default:
				t.Error("invalid page")
			}
		case "/api/v1/keys/12":
			w.WriteHeader(403)
		case "/api/v1/keys/14":
			fmt.Fprint(w, `{"data":{"id":14,"name":"详情","group_id":7,"status":"active","key":"sk-detail"}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer upstream.Close()
	h := a.Router()
	cookie := loginForTest(t, h)
	request := func(method, path, body string, status int) string {
		t.Helper()
		w := call(h, method, path, body, cookie)
		result := w.Body.String()
		for _, secret := range []string{"uak_test_readonly", "sk-first", "sk-manually-entered", "sk-detail", "sk-m****ed"} {
			if strings.Contains(result, secret) {
				t.Fatal("credential exposed in response", path)
			}
		}
		if w.Code != status {
			t.Fatalf("%s: got %d, want %d: %s", path, w.Code, status, result)
		}
		return result
	}
	request("POST", "/api/accounts", jsonString(accountInput{Name: "积木猫", Kind: "aibrickcat", BaseURL: upstream.URL, Enabled: true, AuthMode: "token", Token: "uak_test_readonly", Currency: "USD", QuotaPerUnit: 500000, IntervalSeconds: 300}), 200)
	list := request("GET", "/api/accounts/1/api-keys?page=1", "", 200)
	if !strings.Contains(list, `"masked":true`) || !strings.Contains(list, `"group":"默认"`) {
		t.Fatal("missing key metadata")
	}
	const path = "/api/accounts/1/import-channels"
	request("POST", path, `{"key_ids":[11,13],"protocols":["openai"]}`, 502)
	request("POST", path, `{"key_ids":[15],"protocols":["openai"]}`, 502)
	request("POST", path, `{"key_ids":[12],"protocols":["openai"],"manual_key":"uak_test_readonly"}`, 400)
	request("POST", path, `{"key_ids":[77],"protocols":["openai"],"manual_key":"sk-manually-entered"}`, 502)
	if msg := request("POST", path, `{"key_ids":[12],"protocols":["openai"]}`, 502); !strings.Contains(msg, "手动填写") {
		t.Fatal("missing manual key guidance")
	}
	request("POST", "/api/channels", jsonString(object{"account_id": 1, "name": "manual", "base_url": upstream.URL, "protocol": "openai", "api_key": "uak_test_readonly", "timeout_seconds": 30, "cooldown_seconds": 60}), 400)
	var count int64
	if err := a.DB.Model(&Channel{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("failed batch left partial state")
	}
	const batch = `{"key_ids":[11,14],"protocols":["openai","responses"]}`
	request("POST", "/api/accounts/1/check", "", 200)
	pages.Store(0)
	request("POST", path, batch, 200)
	request("POST", path, batch, 200)
	if pages.Load() != 2 {
		t.Fatal("expected a single scan across pages and no repeat on duplicate import")
	}
	request("POST", path, `{"key_ids":[12],"protocols":["openai"],"manual_key":"sk-manually-entered"}`, 200)
	if got := strings.Count(request("GET", "/api/channels", "", 200), `"multiplier":0.25`); got != 3 {
		t.Fatal("imported channels should immediately show the collected group rate")
	}
	var channels []Channel
	if err := a.DB.Order("id").Find(&channels).Error; err != nil || len(channels) != 3 {
		t.Fatal("expected three imported channels")
	}
	for i, want := range []string{"sk-first", "sk-detail", "sk-manually-entered"} {
		channel := channels[i]
		if plain, err := a.unseal(channel.APIKey); err != nil || plain != want || channel.APIKey == want || channel.UpstreamKeyID == nil {
			t.Fatal("invalid imported key")
		}
	}
	var checked Account
	if err := json.Unmarshal([]byte(request("POST", "/api/accounts/1/check", "", 200)), &checked); err != nil || checked.Status != "ok" || checked.Warnings != "" || checked.Balance == nil || *checked.Balance != 12.5 || checked.Used == nil || *checked.Used != 3 || checked.TodayUsed != nil {
		t.Fatal("invalid collection result")
	}
	for _, channel := range channels {
		rate := readRateSnapshot(checked.Rates).Channels[channel.ID]
		if rate.Multiplier == nil || *rate.Multiplier != 0.25 || rate.Group != "默认" {
			t.Fatal("channel rate did not use group override")
		}
	}
	parts := request("GET", "/api/accounts/1/collection", "", 200)
	if strings.Count(parts, `"status":"restricted"`) != 3 || !strings.Contains(parts, `"status":"unchanged"`) || strings.Contains(parts, "unsupported") {
		t.Fatal("restricted reads must not replace the cumulative fallback or price check")
	}
	if strings.Contains(request("GET", "/api/announcements", "", 200), "尚无公告快照") {
		t.Fatal("unavailable announcements should not prompt repeated collection")
	}
	token := createGroup(t, h, cookie, channels[:1], "priority")
	if w := call(h, "POST", "/v1/chat/completions", `{"model":"my-model","messages":[{"role":"user","content":"hello"}]}`, token); w.Code != 200 {
		t.Fatal(w.Code)
	}
	revoked.Store(true)
	if result := request("POST", "/api/accounts/1/check", "", 200); !strings.Contains(result, `"status":"error"`) || !strings.Contains(result, "401") {
		t.Fatal("revoked personal key did not fail collection")
	}
}

func TestBrickCatOptionalCollection(t *testing.T) {
	a := testApp(t)
	var status atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer uak_test_readonly" {
			t.Error("expected a personal key read")
		}
		switch r.URL.Path {
		case "/api/v1/auth/me":
			fmt.Fprint(w, `{"data":{"balance":12.5}}`)
		case "/api/v1/groups/available":
			fmt.Fprint(w, `{"data":[]}`)
		case "/api/v1/groups/rates":
			fmt.Fprint(w, `{"data":null}`)
		case "/api/v1/usage/dashboard/stats", "/api/v1/subscriptions/progress", "/api/v1/announcements":
			if code := status.Load(); code == 0 {
				fmt.Fprint(w, `{"data":{"total_cost":1,"today_cost":0}}`)
				return
			} else if code != 200 {
				w.WriteHeader(int(code))
				return
			}
			switch r.URL.Path {
			case "/api/v1/usage/dashboard/stats":
				fmt.Fprint(w, `{"data":{"total_actual_cost":4.25,"today_actual_cost":0,"total_cost":90,"today_cost":5}}`)
			case "/api/v1/subscriptions/progress":
				fmt.Fprint(w, `{"data":[{"id":42}]}`)
			case "/api/v1/announcements":
				fmt.Fprint(w, `{"data":{"total":1,"items":[{"id":7,"title":"测试公告"}]}}`)
			}
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()
	account := Account{Name: "积木猫", Kind: brickCatKind, BaseURL: server.URL, AuthMode: "token", Token: a.seal("uak_test_readonly"), IntervalSeconds: 300, CollectionState: `{"today":{"status":"unsupported"}}`}
	if err := a.DB.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	check := func(code int32, want string) *Account {
		t.Helper()
		status.Store(code)
		got, err := a.checkAccount(context.Background(), account.ID)
		if err != nil || got.Status != "ok" || (got.Warnings != "") != (want == "failed") {
			t.Fatalf("unexpected collection result for HTTP %d: %v", code, err)
		}
		parts := collectionState(*got)
		for _, kind := range []string{"used", "today", "subscriptions", "announcements"} {
			if parts[kind].Status != want || parts[kind].AttemptedAt == nil {
				t.Fatalf("%s after HTTP %d: %+v", kind, code, parts[kind])
			}
		}
		return got
	}
	if first := check(403, "restricted"); first.Used != nil || first.TodayUsed != nil || first.TodayCollectedAt != nil {
		t.Fatal("restricted statistics must stay unknown")
	}
	got := check(200, "ok")
	if got.Used == nil || *got.Used != 4.25 || got.TodayUsed == nil || *got.TodayUsed != 0 || got.TodayCollectedAt == nil || !strings.Contains(got.Announcements, "测试公告") || !strings.Contains(got.Subscriptions, `"id":42`) {
		t.Fatal("missing actual usage, subscriptions or announcements")
	}
	for _, stale := range []*Account{check(503, "failed"), check(0, "failed"), check(403, "restricted")} {
		if stale.TodayCollectedAt == nil || !stale.TodayCollectedAt.Equal(*got.TodayCollectedAt) || stale.Announcements != got.Announcements || stale.Subscriptions != got.Subscriptions || stale.Used == nil || *stale.Used != 4.25 {
			t.Fatal("unsuccessful read must preserve previous data and collection time")
		}
	}
}
