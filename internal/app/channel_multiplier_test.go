package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGatewayCustomMultiplierLedger(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { chatResponse(w) }))
	defer server.Close()
	channel := createChannel(t, h, cookie, "direct", server.URL, "openai")
	token := createGroup(t, h, cookie, []Channel{channel}, "priority")
	if err := a.DB.Model(&Group{}).Where("name = ?", "my-model").Update("price_mode", "auto").Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.First(&channel, channel.ID).Error; err != nil {
		t.Fatal(err)
	}
	price := modelPricing{Mode: "token", Reference: true, ChannelIdentity: pricingIdentity(channel), priceRates: priceRates{Input: intPointer(2_000_000), Output: intPointer(8_000_000)}}
	if err := a.DB.Model(&Route{}).Where("channel_id = ?", channel.ID).Update("pricing", jsonString(price)).Error; err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		factor float64
		want   int64
	}{{1, 600}, {0.25, 150}, {0, 0}} {
		if err := a.DB.Model(&channel).Update("custom_multiplier", test.factor).Error; err != nil {
			t.Fatal(err)
		}
		response := call(h, "POST", "/v1/chat/completions", `{"model":"my-model","messages":[{"role":"user","content":"hello"}]}`, token)
		log := latestRequestForTest(t, a)
		if response.Code != 200 || log.CostStatus != "estimated" || log.CostMicros != test.want {
			t.Errorf("factor %g: HTTP %d, cost %d (%s), want %d", test.factor, response.Code, log.CostMicros, log.CostStatus, test.want)
		}
	}
	var ledger KeyUsageDay
	if err := a.DB.Model(&KeyUsageDay{}).Select("SUM(cost_micros) AS cost_micros, SUM(unknown_costs) AS unknown_costs").Scan(&ledger).Error; err != nil || ledger.CostMicros != 750 || ledger.UnknownCosts != 0 {
		t.Fatalf("unexpected key ledger: %+v, %v", ledger, err)
	}
}

func TestFullPriceSyncUsesCurrentCustomMultiplierInGateway(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	mockPriceSources(t, a, nil)
	account := Account{Name: "site", Kind: "sub2api", AuthMode: "token", Currency: "USD", Enabled: true}
	var channel Channel
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/model-plaza" {
			chatResponse(w)
			return
		}
		// 报价请求在途时，管理员修改了自定义倍率。
		if err := a.DB.Model(&Channel{}).Where("id = ?", channel.ID).Update("custom_multiplier", 0.25).Error; err != nil {
			t.Error(err)
		}
		fmt.Fprint(w, `{"data":{"groups":[{"id":7,"models":[{"name":"upstream-model","pricing":{"billing_mode":"token","input_price":0.000002,"output_price":0.000008}}]}]}}`)
	}))
	defer server.Close()
	account.BaseURL = server.URL
	if err := a.DB.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	channel = Channel{AccountID: &account.ID, Name: "linked", BaseURL: server.URL, APIKey: a.seal("mock-key"), Protocol: "openai", Enabled: true, TimeoutSeconds: 5, CustomMultiplier: floatPointer(0.1)}
	if err := a.DB.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	rates := rateSnapshot{Channels: map[uint]channelRate{channel.ID: {upstreamRate: upstreamRate{GroupID: "7", Multiplier: floatPointer(0.1)}, Identity: channelRateIdentity(channel)}}}
	if err := a.DB.Model(&account).Update("rates", jsonString(rates)).Error; err != nil {
		t.Fatal(err)
	}
	token := createGroup(t, h, cookie, []Channel{channel}, "priority")
	if err := a.DB.Model(&Group{}).Where("name = ?", "my-model").Update("price_mode", "auto").Error; err != nil {
		t.Fatal(err)
	}
	sync, err := a.syncPricesContext(context.Background())
	if err != nil || sync.Synced != 1 || len(sync.Unmatched) != 0 {
		t.Fatalf("price sync: %+v, %v", sync, err)
	}
	var route Route
	if err := a.DB.First(&route).Error; err != nil || route.Pricing == nil || route.Pricing.AppliedMultiplier == nil || *route.Pricing.AppliedMultiplier != 0.25 {
		t.Fatalf("stale site pricing: %+v, %v", route.Pricing, err)
	}
	response := call(h, "POST", "/v1/chat/completions", `{"model":"my-model","messages":[{"role":"user","content":"hello"}]}`, token)
	log := latestRequestForTest(t, a)
	if response.Code != 200 || log.CostStatus != "estimated" || log.CostMicros != 150 {
		t.Fatalf("gateway did not use updated site price exactly once: %+v", log)
	}
}

func TestChannelCustomMultiplierSaveAndClear(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	channel := createChannel(t, h, cookie, "custom multiplier", "https://example.invalid", "openai")
	path := fmt.Sprintf("/api/channels/%d", channel.ID)
	input := object{
		"name": channel.Name, "base_url": channel.BaseURL, "protocols": []string{"openai"}, "enabled": true,
		"timeout_seconds": 5, "cooldown_seconds": 60, "custom_multiplier": 0.25,
	}
	if response := call(h, http.MethodPut, path, jsonString(input), cookie); response.Code != http.StatusOK {
		t.Fatalf("set custom multiplier: %d %s", response.Code, response.Body.String())
	}
	var saved Channel
	if err := a.DB.First(&saved, channel.ID).Error; err != nil || saved.CustomMultiplier == nil || *saved.CustomMultiplier != 0.25 {
		t.Fatalf("custom multiplier not persisted: %+v, %v", saved, err)
	}
	delete(input, "custom_multiplier")
	if response := call(h, http.MethodPut, path, jsonString(input), cookie); response.Code != http.StatusOK {
		t.Fatalf("save without custom multiplier: %d %s", response.Code, response.Body.String())
	}
	if err := a.DB.First(&saved, channel.ID).Error; err != nil || saved.CustomMultiplier == nil || *saved.CustomMultiplier != 0.25 {
		t.Fatalf("omitted custom multiplier was cleared: %+v, %v", saved, err)
	}
	input["custom_multiplier"] = 0.25
	if response := call(h, http.MethodPut, path, jsonString(input), cookie); response.Code != http.StatusOK {
		t.Fatalf("repeat channel save: %d %s", response.Code, response.Body.String())
	}
	input["custom_multiplier"] = 0.0
	if response := call(h, http.MethodPut, path, jsonString(input), cookie); response.Code != http.StatusOK {
		t.Fatalf("set zero custom multiplier: %d %s", response.Code, response.Body.String())
	}
	if err := a.DB.First(&saved, channel.ID).Error; err != nil || saved.CustomMultiplier == nil || *saved.CustomMultiplier != 0 {
		t.Fatalf("zero custom multiplier was not preserved: %+v, %v", saved, err)
	}
	for _, invalid := range []any{-0.1, "NaN", "Infinity", "0.25", true, []float64{1}} {
		input["custom_multiplier"] = invalid
		if response := call(h, http.MethodPut, path, jsonString(input), cookie); response.Code != http.StatusBadRequest {
			t.Fatalf("invalid custom multiplier accepted: %v", invalid)
		}
	}
	if err := a.DB.First(&saved, channel.ID).Error; err != nil || saved.CustomMultiplier == nil || *saved.CustomMultiplier != 0 {
		t.Fatalf("invalid multiplier changed persisted value: %+v, %v", saved, err)
	}
	input["custom_multiplier"] = nil
	if response := call(h, http.MethodPut, path, jsonString(input), cookie); response.Code != http.StatusOK {
		t.Fatalf("clear custom multiplier: %d %s", response.Code, response.Body.String())
	}
	if err := a.DB.First(&saved, channel.ID).Error; err != nil || saved.CustomMultiplier != nil {
		t.Fatalf("custom multiplier not cleared: %+v, %v", saved, err)
	}
}

func TestCustomMultiplierOverridesCollectedRateAndPricesReferenceForUnlinkedChannel(t *testing.T) {
	a := testApp(t)
	factor := 0.25
	channel := Channel{ID: 7, Name: "direct", CustomMultiplier: &factor}
	price := &modelPricing{Mode: "token", Source: "reference", Reference: true, ChannelIdentity: pricingIdentity(channel), priceRates: priceRates{Input: intPointer(2_000_000), Output: intPointer(8_000_000)}}
	var log RequestLog
	a.recordRequestCost(&log, completion{Input: 100, Output: 20, UsageSeen: true, InputSeen: true, OutputSeen: true}, Group{PriceMode: "auto"}, Route{Pricing: price}, channel, requestRate{})
	if log.CostMicros != 90 || log.CostStatus != "estimated" || log.CostDetail == nil || !log.CostDetail.MultiplierApplied || log.CostDetail.Multiplier == nil || *log.CostDetail.Multiplier != factor {
		t.Fatalf("unlinked channel custom multiplier not applied: %+v", log)
	}

	account := Account{Name: "linked", Status: "error", Warnings: "倍率采集失败"}
	if err := a.DB.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	channel.AccountID = &account.ID
	if err := a.DB.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	collected := 0.1
	snapshot := rateSnapshot{Channels: map[uint]channelRate{channel.ID: {
		upstreamRate: upstreamRate{Group: "采集分组", Multiplier: &collected}, Identity: channelRateIdentity(channel),
	}}}
	if err := a.DB.Model(&account).Update("rates", jsonString(snapshot)).Error; err != nil {
		t.Fatal(err)
	}
	rate := a.recordRequestRoute(&log, Route{}, channel, "openai")
	if rate.Multiplier == nil || *rate.Multiplier != factor || rate.Stale || rate.Group != "采集分组" {
		t.Fatalf("custom multiplier did not override stale collected rate: %+v", rate)
	}
	price.ChannelIdentity = pricingIdentity(channel)
	var linkedLog RequestLog
	a.recordRequestCost(&linkedLog, completion{Input: 100, Output: 20, UsageSeen: true, InputSeen: true, OutputSeen: true}, Group{PriceMode: "auto"}, Route{Pricing: price}, channel, rate)
	if linkedLog.CostMicros != 90 || linkedLog.CostStatus != "estimated" || linkedLog.CostDetail == nil || !linkedLog.CostDetail.MultiplierApplied {
		t.Fatalf("unmatched upstream group custom multiplier not applied: %+v", linkedLog)
	}
}

func TestCustomMultiplierScalesMatchedAccountPrice(t *testing.T) {
	factor, collected := 0.25, 0.1
	accountID := uint(3)
	channel := Channel{ID: 9, AccountID: &accountID, BaseURL: "https://example.invalid", CustomMultiplier: &factor}
	account := Account{ID: accountID, BaseURL: channel.BaseURL, Rates: jsonString(rateSnapshot{Channels: map[uint]channelRate{
		channel.ID: {upstreamRate: upstreamRate{GroupID: "pro", Multiplier: &collected}, Identity: channelRateIdentity(channel)},
	}})}
	catalog := accountPrices{"pro": {"model": {Mode: "token", priceRates: priceRates{Input: intPointer(2_000_000), Output: intPointer(8_000_000)}}}}
	price, reason := upstreamRoutePrice(account, channel, "model", catalog)
	if reason != "" || price == nil || price.Input == nil || *price.Input != 500_000 || price.AppliedMultiplier == nil || *price.AppliedMultiplier != factor {
		t.Fatalf("matched account price ignored custom multiplier: %+v, %q", price, reason)
	}
	catalog["pro"]["model"].Note = "使用图片独立倍率"
	price, reason = upstreamRoutePrice(account, channel, "model", catalog)
	if reason != "" || price == nil || price.AppliedMultiplier == nil || *price.AppliedMultiplier != 1 {
		t.Fatalf("independent price scaled: %+v, %q", price, reason)
	}
	var log RequestLog
	(&App{}).recordRequestCost(&log, completion{Input: 100, Output: 20, UsageSeen: true, InputSeen: true, OutputSeen: true}, Group{PriceMode: "auto"}, Route{Pricing: price}, channel, requestRate{})
	if log.CostMicros != 360 || log.CostStatus != "estimated" {
		t.Fatalf("non-USD independent price rejected: %+v", log)
	}
}

func TestChangedCustomMultiplierDoesNotUsePreviouslyScaledPrice(t *testing.T) {
	a := testApp(t)
	factor, previous := 0.25, 0.1
	channel := Channel{ID: 7, CustomMultiplier: &factor}
	price := &modelPricing{Mode: "token", ChannelIdentity: pricingIdentity(channel), MultiplierIncluded: true, AppliedMultiplier: &previous, priceRates: priceRates{Input: intPointer(200_000), Output: intPointer(800_000)}}
	var log RequestLog
	a.recordRequestCost(&log, completion{Input: 100, Output: 20, UsageSeen: true, InputSeen: true, OutputSeen: true}, Group{PriceMode: "auto"}, Route{Pricing: price}, channel, requestRate{})
	if log.CostStatus != "unknown" || log.CostMicros != 0 || log.CostWarning != "渠道倍率已变化，请重新同步价格" {
		t.Fatalf("stale multiplier-included price used: %+v", log)
	}
}
