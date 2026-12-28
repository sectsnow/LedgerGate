package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRequestMetricsUsagePresenceAndOutputDetection(t *testing.T) {
	for _, test := range []struct {
		protocol, body string
		input          int64
		read, write    bool
	}{
		{"openai", `{"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":40,"cache_creation_tokens":10},"completion_tokens_details":{"reasoning_tokens":6}}}`, 100, true, true},
		{"responses", `{"usage":{"input_tokens":100,"output_tokens":20,"input_tokens_details":{"cached_tokens":40,"cache_creation_tokens":10}}}`, 100, true, true},
		{"anthropic", `{"usage":{"input_tokens":50,"output_tokens":20,"cache_read_input_tokens":40,"cache_creation_input_tokens":10}}`, 100, true, true},
		{"openai", `{"usage":{"prompt_tokens":100,"completion_tokens":20}}`, 100, false, false},
		{"openai", `{"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":0,"cache_creation_tokens":0}}}`, 100, true, true},
		{"openai", `{"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_cache_hit_tokens":40}}`, 100, true, false},
	} {
		value, _ := decodeJSON([]byte(test.body))
		result := completion{}
		result.applyUsage(obj(value), test.protocol)
		if result.Input != test.input || !result.UsageSeen || result.CacheReadSeen != test.read || result.CacheWriteSeen != test.write || result.UsageWarning != "" {
			t.Fatalf("incorrect usage presence for %s: %+v", test.body, result)
		}
	}
	for _, raw := range []string{`-1`, `1.5`, `"100"`, `1e40`, `null`} {
		value, _ := decodeJSON([]byte(`{"usage":{"prompt_tokens":` + raw + `,"completion_tokens":20}}`))
		result := completion{}
		result.applyUsage(obj(value), "openai")
		if result.UsageWarning == "" {
			t.Fatal("invalid usage accepted", raw)
		}
	}
	for _, test := range []struct {
		protocol, data string
		output         bool
	}{
		{"openai", `{"choices":[{"delta":{"role":"assistant","content":""}}]}`, false},
		{"openai", `{"usage":{"completion_tokens":20},"choices":[]}`, false},
		{"openai", `{"choices":[{"delta":{"reasoning_content":"think"}}]}`, true},
		{"openai", `{"choices":[{"delta":{"tool_calls":[{"function":{"name":"search"}}]}}]}`, true},
		{"responses", `{"type":"response.created","response":{"id":"r"}}`, false},
		{"responses", `{"type":"response.output_text.delta","delta":"hello"}`, true},
		{"anthropic", `{"type":"message_start","message":{"role":"assistant"}}`, false},
		{"anthropic", `{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"think"}}`, true},
		{"anthropic", `{"type":"content_block_start","content_block":{"type":"tool_use","name":"search"}}`, true},
	} {
		if got := streamEventHasOutput(sseEvent{Data: test.data}, test.protocol); got != test.output {
			t.Fatalf("wrong first-content detection for %s", test.data)
		}
	}
	for _, test := range []struct {
		body object
		want string
	}{
		{object{"reasoning_effort": "max"}, "max"},
		{object{"reasoning": object{"effort": "high"}}, "high"},
		{object{"output_config": object{"effort": "medium"}}, "medium"},
		{object{"thinking": object{"type": "enabled", "budget_tokens": int64(1024)}}, "enabled · 1024 Token"},
		{object{"reasoning_effort": strings.Repeat("长", 100)}, strings.Repeat("长", 80)},
	} {
		if got := reasoningEffort(test.body); got != test.want {
			t.Fatalf("reasoning label %q, want %q", got, test.want)
		}
	}
}

func TestGatewayIncompleteTokenUsageIsUnknown(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100}}`)
	}))
	defer server.Close()
	token := createGroup(t, h, cookie, []Channel{createChannel(t, h, cookie, "usage", server.URL, "openai")}, "priority")
	response := call(h, "POST", "/v1/chat/completions", `{"model":"my-model","messages":[{"role":"user","content":"hello"}]}`, token)
	log := latestRequestForTest(t, a)
	if response.Code != 200 || log.InputTokens != 100 || log.UsageWarning == "" || log.CostStatus != "unknown" || log.CostMicros != 0 {
		t.Fatalf("partial usage incorrectly charged: %+v", log)
	}
	var ledger KeyUsageDay
	if err := a.DB.First(&ledger).Error; err != nil || ledger.UnknownCosts != 1 || ledger.CostMicros != 0 {
		t.Fatalf("incorrect ledger: %+v, %v", ledger, err)
	}
}

func TestGatewayInterruptedStreamKeepsIncompleteUsageWarning(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}],\"usage\":{\"prompt_tokens\":30}}\n\n")
		w.(http.Flusher).Flush()
	}))
	defer upstream.Close()
	channel := createChannel(t, h, cookie, "interrupted usage", upstream.URL, "openai")
	token := createGroup(t, h, cookie, []Channel{channel}, "priority")
	response := call(h, "POST", "/v1/chat/completions", `{"model":"my-model","stream":true,"messages":[{"role":"user","content":"hello"}]}`, token)
	log := latestRequestForTest(t, a)
	if response.Code != 200 || log.InputTokens != 30 || log.UsageWarning == "" || log.CostStatus != "unknown" || log.CostMicros != 0 || log.State != "failed" {
		t.Fatalf("interrupted partial usage was not preserved as incomplete: status=%d log=%+v body=%s", response.Code, log, response.Body.String())
	}
	var summary RequestSummary
	if err := a.DB.First(&summary, log.ID).Error; err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Request RequestLog `json:"request"`
		Detail  struct {
			Attempts []requestAttempt `json:"attempts"`
		} `json:"detail"`
	}
	if err := json.Unmarshal([]byte(summary.Data), &stored); err != nil || stored.Request.UsageWarning == "" || len(stored.Detail.Attempts) != 1 {
		t.Fatalf("summary lost incomplete usage or attempt: %s (%v)", summary.Data, err)
	}
	var attempt RequestAttemptHour
	if err := a.DB.First(&attempt, "channel_id = ?", channel.ID).Error; err != nil || attempt.Attempts != 1 || attempt.InputTokens != 0 || attempt.KnownCosts != 0 {
		t.Fatalf("incomplete usage was attributed as complete attempt metrics: %+v %v", attempt, err)
	}
}

func TestRequestCostUsageCompleteness(t *testing.T) {
	a := &App{}
	var log RequestLog
	group := Group{PriceMode: "manual", InputPriceMicros: 2_000_000, OutputPriceMicros: 8_000_000}
	var usage completion
	usage.applyUsage(object{"usage": object{"output_tokens": 0}}, "responses")
	a.recordRequestCost(&log, usage, group, Route{}, Channel{}, requestRate{})
	if log.CostStatus != "unknown" || log.UsageWarning == "" {
		t.Fatal("missing input was treated as zero")
	}
	fixed := &modelPricing{Mode: "request", UnitPrice: intPointer(123), ChannelIdentity: pricingIdentity(Channel{})}
	a.recordRequestCost(&log, usage, Group{PriceMode: "auto"}, Route{Pricing: fixed}, Channel{}, requestRate{})
	if log.CostMicros != 123 || log.CostStatus != "estimated" {
		t.Fatal("partial usage prevented fixed per-request billing")
	}
	usage.applyUsage(object{"usage": object{"input_tokens": 100}}, "responses")
	a.recordRequestCost(&log, usage, group, Route{}, Channel{}, requestRate{})
	if log.UsageWarning != "" || log.CostStatus != "estimated" || log.CostMicros != 200 {
		t.Fatalf("split usage or explicit zero output rejected: %+v", log)
	}
}

func TestRequestCostRejectsChangedUpstreamGroup(t *testing.T) {
	a := &App{}
	factor := 0.5
	price := &modelPricing{Mode: "token", MultiplierIncluded: true, AppliedMultiplier: &factor, RateGroupID: "old", ChannelIdentity: pricingIdentity(Channel{}), priceRates: priceRates{Input: intPointer(2_000_000), Output: intPointer(8_000_000)}}
	result := completion{Input: 10, Output: 5, UsageSeen: true, InputSeen: true, OutputSeen: true}
	var log RequestLog
	a.recordRequestCost(&log, result, Group{PriceMode: "auto"}, Route{Pricing: price}, Channel{}, requestRate{Multiplier: &factor, GroupID: "new"})
	if log.CostStatus != "unknown" || log.CostMicros != 0 || !strings.Contains(log.CostWarning, "上游分组") {
		t.Fatalf("changed upstream group used stale price: %+v", log)
	}
}

func TestRequestCostRejectsMissingRateGroupEvenWithCustomMultiplier(t *testing.T) {
	a := &App{}
	factor := 0.1
	channel := Channel{CustomMultiplier: &factor}
	price := &modelPricing{Mode: "token", MultiplierIncluded: true, AppliedMultiplier: &factor, RateGroupID: "7", ChannelIdentity: pricingIdentity(channel), priceRates: priceRates{Input: intPointer(2_000_000), Output: intPointer(8_000_000)}}
	for _, groupID := range []string{"", "8"} {
		var log RequestLog
		rate := requestRate{Multiplier: &factor, GroupID: groupID}
		a.recordRequestCost(&log, completion{Input: 100, Output: 20, UsageSeen: true, InputSeen: true, OutputSeen: true}, Group{PriceMode: "auto"}, Route{Pricing: price}, channel, rate)
		if log.CostStatus != "unknown" || log.CostMicros != 0 || !strings.Contains(log.CostWarning, "上游分组") {
			t.Fatalf("missing or changed group %q used baked site price: %+v", groupID, log)
		}
	}
}

func TestOrdinaryRateGroupNameMayContainIndependentRateWords(t *testing.T) {
	factor := 0.1
	channel := Channel{CustomMultiplier: &factor}
	price := &modelPricing{Mode: "token", MultiplierIncluded: true, AppliedMultiplier: &factor, RateGroupID: "7", Note: "普通组名：使用图片独立倍率（并非独立费率）", ChannelIdentity: pricingIdentity(channel), priceRates: priceRates{Input: intPointer(2_000_000), Output: intPointer(8_000_000)}}
	if price.hasIndependentRate() {
		t.Fatal("ordinary upstream group label was treated as an independent image or video rate")
	}
	price.Note = "A；使用图片独立倍率；B · 已应用 0.1× 倍率"
	if price.hasIndependentRate() {
		t.Fatal("a group name containing a legacy note bypassed the rate check")
	}
	legacy := &modelPricing{Mode: "image", Note: "普通组 · 已应用 1× 倍率；使用图片独立倍率"}
	if !legacy.hasIndependentRate() {
		t.Fatal("legacy independent image price was not recognized")
	}
}

func TestRequestMetricsCostSnapshotAndMultiplier(t *testing.T) {
	a := testApp(t)
	accountID := uint(1)
	channel := Channel{ID: 1, AccountID: &accountID, BaseURL: "https://example.invalid", APIKey: "fixture"}
	price := &modelPricing{Mode: "token", Source: "reference", Reference: true, ChannelIdentity: pricingIdentity(channel), priceRates: priceRates{Input: intPointer(2_000_000), Output: intPointer(8_000_000), CacheRead: intPointer(500_000), CacheWrite: intPointer(3_000_000)}}
	group := Group{PriceMode: "auto"}
	route := Route{Pricing: price}
	result := completion{Input: 100, Output: 20, CacheRead: 40, CacheWrite: 10, UsageSeen: true, InputSeen: true, OutputSeen: true, usageDetails: usageDetails{CacheReadSeen: true, CacheWriteSeen: true}}
	factor := 0.1
	rate := requestRate{Linked: true, Multiplier: &factor, Group: "Pro"}
	var log RequestLog
	a.recordRequestCost(&log, result, group, route, channel, rate)
	if log.CostMicros != 31 || log.CostStatus != "estimated" || log.CostDetail == nil || log.CostDetail.BaseCostMicros != 310 || !log.CostDetail.MultiplierApplied || !log.UsageRecorded {
		t.Fatalf("cache pricing or multiplier incorrect: %+v", log)
	}
	// 先对完整金额乘倍率，最后只舍入一次。
	tiny := &modelPricing{Mode: "token", priceRates: priceRates{Input: intPointer(500_000), Output: intPointer(0)}}
	half := 0.5
	if cost, _, _ := pricedCost(completion{Input: 1, UsageSeen: true}, tiny, &half); cost != 0 {
		t.Fatal("multiplier applied after intermediate rounding", cost)
	}
	manual := Group{PriceMode: "manual", InputPriceMicros: 2_000_000, OutputPriceMicros: 8_000_000, Pricing: price}
	a.recordRequestCost(&log, result, manual, route, channel, rate)
	if log.CostMicros != 310 || log.CostDetail.MultiplierApplied {
		t.Fatal("manual final prices discounted a second time")
	}
	site := scaledPricing(price, factor)
	site.Reference, site.MultiplierIncluded, site.AppliedMultiplier = false, true, &factor
	a.recordRequestCost(&log, result, group, Route{Pricing: site}, channel, rate)
	if log.CostMicros != 31 || !log.CostDetail.RatesIncludeMultiplier {
		t.Fatal("site prices discounted twice")
	}
	independent := &modelPricing{Mode: "token", Note: "使用图片独立倍率", MultiplierIncluded: true, AppliedMultiplier: floatPointer(1), ChannelIdentity: pricingIdentity(channel), priceRates: price.priceRates}
	a.recordRequestCost(&log, result, group, Route{Pricing: independent}, channel, rate)
	if log.CostMicros != 310 || log.CostStatus != "estimated" || log.CostDetail == nil || log.CostDetail.Multiplier == nil || *log.CostDetail.Multiplier != 1 {
		t.Fatalf("independent multiplier price was treated as stale: %+v", log)
	}
	rate.Stale = true
	a.recordRequestCost(&log, result, group, route, channel, rate)
	if log.CostMicros != 310 || log.CostWarning == "" || log.CostDetail.MultiplierApplied {
		t.Fatal("stale multiplier silently applied")
	}
	result.UsageWarning = "invalid usage"
	a.recordRequestCost(&log, result, group, route, channel, rate)
	if log.CostStatus != "unknown" || log.CostMicros != 0 {
		t.Fatal("invalid usage presented as a known charge")
	}
	a.recordRequestCost(&log, result, group, Route{}, channel, rate)
	if log.CostDetail != nil || log.CostSource != "" {
		t.Fatal("fallback to unpriced route kept previous attempt's price snapshot")
	}
	zero := 0.0
	if cost, status, _ := pricedCost(completion{Input: 1, UsageSeen: true}, tiny, &zero); cost != 0 || status != "estimated" {
		t.Fatal("explicit zero multiplier not treated as a known free price")
	}
	huge := 1e30
	if cost, _, warning := pricedCost(completion{Input: 1, UsageSeen: true}, tiny, &huge); cost <= 0 || warning == "" {
		t.Fatal("overflow fee did not preserve its warning")
	}
}

func TestRequestMetricsGatewayTimingsAndSnapshots(t *testing.T) {
	for _, protocol := range []string{"openai", "responses", "anthropic", "openai-json", "cross"} {
		t.Run(protocol, func(t *testing.T) {
			a := testApp(t)
			from, to, stream := protocol, protocol, true
			if protocol == "openai-json" {
				from, to, stream = "openai", "openai", false
			}
			if protocol == "cross" {
				from, to = "openai", "responses"
			}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !stream {
					chatResponse(w)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				emit := func(data string) { fmt.Fprintf(w, "data: %s\n\n", data); w.(http.Flusher).Flush() }
				switch from {
				case "openai":
					emit(`{"id":"upstream","choices":[{"index":0,"delta":{"role":"assistant"}}]}`)
				case "responses":
					emit(`{"type":"response.created","response":{"id":"upstream"}}`)
				case "anthropic":
					emit(`{"type":"message_start","message":{"id":"upstream","type":"message","usage":{"input_tokens":50,"output_tokens":0,"cache_read_input_tokens":40,"cache_creation_input_tokens":10}}}`)
				}
				time.Sleep(35 * time.Millisecond)
				switch from {
				case "openai":
					emit(`{"choices":[{"index":0,"delta":{"content":"hello"}}]}`)
				case "responses":
					emit(`{"type":"response.output_text.delta","delta":"hello"}`)
				case "anthropic":
					emit(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`)
				}
				time.Sleep(35 * time.Millisecond)
				switch from {
				case "openai":
					emit(`{"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":40,"cache_creation_tokens":10},"completion_tokens_details":{"reasoning_tokens":6}}}`)
					emit(`[DONE]`)
				case "responses":
					emit(`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":100,"output_tokens":20,"input_tokens_details":{"cached_tokens":40,"cache_creation_tokens":10},"output_tokens_details":{"reasoning_tokens":6}}}}`)
				case "anthropic":
					emit(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":20}}`)
					emit(`{"type":"message_stop"}`)
				}
			}))
			defer upstream.Close()
			h := a.Router()
			cookie := loginForTest(t, h)
			channel := createChannel(t, h, cookie, "original channel", upstream.URL, from)
			group := Group{Name: "client-alias", Strategy: "weighted", PriceMode: "manual", InputPriceMicros: 2_000_000, OutputPriceMicros: 8_000_000, Pricing: &modelPricing{priceRates: priceRates{CacheRead: intPointer(500_000), CacheWrite: intPointer(3_000_000)}}, Routes: []Route{{ChannelID: channel.ID, Model: "actual-upstream-model", Weight: 1}}}
			if err := a.DB.Create(&group).Error; err != nil {
				t.Fatal(err)
			}
			keyResponse := call(h, "POST", "/api/keys", `{"name":"Ubuntu"}`, cookie)
			var key struct{ Token string }
			if json.Unmarshal(keyResponse.Body.Bytes(), &key) != nil || key.Token == "" {
				t.Fatal("key creation failed")
			}
			body := object{"model": group.Name, "stream": stream, "messages": []any{object{"role": "user", "content": "hello"}}}
			if to == "responses" {
				delete(body, "messages")
				body["input"] = "hello"
			}
			if protocol != "cross" {
				switch to {
				case "openai":
					body["reasoning_effort"] = "max"
				case "responses":
					body["reasoning"] = object{"effort": "max"}
				case "anthropic":
					body["output_config"] = object{"effort": "max"}
				}
			}
			response := call(h, "POST", requestPath(to), jsonString(body), key.Token)
			if response.Code != 200 {
				t.Fatal(response.Code, response.Body.String())
			}
			log := latestRequestForTest(t, a)
			if log.MetricsVersion != 3 || log.KeyName != "Ubuntu" || log.ChannelName != channel.Name || log.Model != group.Name || log.UpstreamModel != "actual-upstream-model" || log.Protocol != to || log.UpstreamProtocol != from || !log.UsageRecorded || log.StartedAt == nil || log.FinishedAt == nil {
				t.Fatalf("missing request snapshot: %+v", log)
			}
			if protocol != "cross" && log.ReasoningEffort != "max" {
				t.Fatal("reasoning effort not retained")
			}
			if stream {
				if log.FirstTokenMS == nil || *log.FirstTokenMS < 25 || log.FirstContentMS == nil || *log.FirstContentMS != *log.FirstTokenMS || log.GenerationMS == nil || *log.GenerationMS < 25 || log.FirstByteMS == nil || *log.FirstByteMS >= *log.FirstTokenMS || log.CostMicros != 310 || log.InputTokens != 100 || !log.CacheReadRecorded || log.CacheReadTokens != 40 {
					t.Fatalf("metadata counted as first content or invalid cost: %+v", log)
				}
			} else if log.FirstTokenMS != nil || log.FirstContentMS != nil || log.GenerationMS != nil || log.CostMicros != 600 || log.CacheReadRecorded {
				t.Fatal("non-stream latency or unknown cache usage invented")
			}
			if err := a.DB.Model(&channel).Update("name", "renamed channel").Error; err != nil {
				t.Fatal(err)
			}
			saved, _, found := a.cachedRequestDetail(log.ID)
			if !found || saved.ChannelName != "original channel" || saved.KeyName != "Ubuntu" || saved.CostDetail == nil {
				t.Fatal("history depends on current channel or missing price snapshot")
			}
		})
	}
}
