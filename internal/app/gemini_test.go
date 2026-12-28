package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
)

func geminiReplyForTest() object {
	return object{
		"responseId": "gemini-response", "modelVersion": "real-upstream-version",
		"candidates": []any{object{"index": 0, "finishReason": "STOP", "content": object{"role": "model", "parts": []any{
			object{"text": "OK", "thoughtSignature": "opaque-signature"},
			object{"functionCall": object{"name": "weather", "args": object{"city": "杭州"}}, "thoughtSignature": "tool-signature"},
			object{"inlineData": object{"mimeType": "image/png", "data": "ZGVtbw=="}},
		}}}},
		"usageMetadata": object{"promptTokenCount": 1000, "toolUsePromptTokenCount": 20, "candidatesTokenCount": 70, "thoughtsTokenCount": 30, "cachedContentTokenCount": 600, "totalTokenCount": 1120},
	}
}

func geminiStreamForTest() string {
	body := geminiReplyForTest()
	candidate := obj(array(body["candidates"])[0])
	frames := []object{
		{"responseId": body["responseId"], "modelVersion": body["modelVersion"]},
		{"candidates": []any{object{"index": 0, "content": candidate["content"]}}},
		{"candidates": []any{object{"index": 0, "finishReason": "STOP"}}},
		{"usageMetadata": body["usageMetadata"]},
	}
	var text strings.Builder
	for _, frame := range frames {
		fmt.Fprintf(&text, "data: %s\n\n", jsonString(frame))
	}
	return text.String()
}

func TestGeminiUsageAndPartialUpdates(t *testing.T) {
	var result completion
	result.applyUsage(geminiReplyForTest(), "gemini")
	if result.Input != 1020 || result.Output != 100 || result.CacheRead != 600 || result.ReasoningTokens == nil || *result.ReasoningTokens != 30 || !result.CacheReadSeen || !result.InputSeen || !result.OutputSeen || result.UsageWarning != "" {
		t.Fatalf("Gemini usage lost or double counted: %+v", result)
	}
	if cost, status, warning := pricedCost(result, cacheTestPrice()); cost != 1960 || status != "estimated" || warning != "" {
		t.Fatalf("wrong Gemini cost %d/%s/%s", cost, status, warning)
	}
	result.applyUsage(object{"usageMetadata": object{"candidatesTokenCount": 90}}, "gemini")
	result.applyUsage(object{"usageMetadata": object{"thoughtsTokenCount": 40, "totalTokenCount": 1150}}, "gemini")
	if result.Input != 1020 || result.Output != 130 || result.CacheRead != 600 || *result.ReasoningTokens != 40 || result.UsageWarning != "" {
		t.Fatalf("partial cumulative usage lost: %+v", result)
	}
	for _, field := range []string{"promptTokenCount", "toolUsePromptTokenCount", "candidatesTokenCount", "thoughtsTokenCount", "cachedContentTokenCount", "totalTokenCount"} {
		for _, bad := range []any{-1, 1.5, "100", 1e16} {
			var invalid completion
			body := geminiReplyForTest()
			obj(body["usageMetadata"])[field] = bad
			invalid.applyUsage(body, "gemini")
			if invalid.UsageWarning == "" {
				t.Fatalf("invalid usage accepted: %s=%v", field, bad)
			}
		}
	}
	var inconsistent completion
	body := geminiReplyForTest()
	obj(body["usageMetadata"])["totalTokenCount"] = 1200
	inconsistent.applyUsage(body, "gemini")
	if inconsistent.UsageWarning == "" {
		t.Fatal("inconsistent total accepted for pricing")
	}
}

func TestGeminiUsageValidatesMergedComponentsAndTotal(t *testing.T) {
	var result completion
	result.applyUsage(object{"usageMetadata": object{"totalTokenCount": 13}}, "gemini")
	if result.InputSeen || result.OutputSeen || result.UsageWarning != "" {
		t.Fatalf("total-only frame invented output usage or warned too early: %+v", result)
	}
	result.applyUsage(object{"usageMetadata": object{"promptTokenCount": 10}}, "gemini")
	if result.UsageWarning != "" {
		t.Fatalf("split input frame warned before output arrived: %+v", result)
	}
	result.applyUsage(object{"usageMetadata": object{"candidatesTokenCount": 3}}, "gemini")
	if result.Input != 10 || result.Output != 3 || !result.InputSeen || !result.OutputSeen || result.UsageWarning != "" {
		t.Fatalf("merged matching components were not accepted: %+v", result)
	}

	result.applyUsage(object{"usageMetadata": object{"totalTokenCount": 60}}, "gemini")
	if result.UsageWarning == "" {
		t.Fatal("inconsistent merged total was accepted")
	}
	result.applyUsage(object{"usageMetadata": object{"totalTokenCount": 13}}, "gemini")
	if result.UsageWarning != "" {
		t.Fatalf("corrected final total retained stale mismatch warning: %+v", result)
	}

	var partial completion
	partial.applyUsage(object{"usageMetadata": object{"promptTokenCount": 10, "thoughtsTokenCount": 2, "totalTokenCount": 15}}, "gemini")
	if partial.OutputSeen || partial.ReasoningTokens == nil || *partial.ReasoningTokens != 2 {
		t.Fatalf("reasoning alone was recorded as complete output: %+v", partial)
	}
	partial.applyUsage(object{"usageMetadata": object{"candidatesTokenCount": 3}}, "gemini")
	if partial.Output != 5 || partial.UsageWarning != "" {
		t.Fatalf("late candidate count did not complete output: %+v", partial)
	}
	partial.applyUsage(object{"usageMetadata": object{"totalTokenCount": 30, "cachedContentTokenCount": -1}}, "gemini")
	partial.applyUsage(object{"usageMetadata": object{"totalTokenCount": 15}}, "gemini")
	if partial.UsageWarning == "" {
		t.Fatal("corrected total erased invalid cache data warning")
	}

	var zero completion
	zero.applyUsage(object{"usageMetadata": object{"promptTokenCount": 0, "candidatesTokenCount": 0, "totalTokenCount": 0}}, "gemini")
	if !zero.InputSeen || !zero.OutputSeen || zero.UsageWarning != "" {
		t.Fatalf("known zero usage was treated as missing: %+v", zero)
	}
}

func TestGeminiGatewayPreservesNativePayloadAndAccounting(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			a := testApp(t)
			h := a.Router()
			cookie := loginForTest(t, h)
			requestBody := `{"contents":[{"role":"user","parts":[{"text":"你好"},{"functionResponse":{"name":"weather","response":{"temperature":20}},"thoughtSignature":"input-signature"},{"inlineData":{"mimeType":"image/png","data":"ZGVtbw=="}}]}],"systemInstruction":{"parts":[{"text":"be concise"}]},"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}},"tools":[{"googleSearch":{}}],"cachedContent":"cachedContents/demo"}`
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				wantPath := "/v1beta/models/upstream-model:generateContent"
				if stream {
					wantPath = "/v1beta/models/upstream-model:streamGenerateContent"
				}
				if r.URL.Path != wantPath || (r.URL.Query().Get("alt") == "sse") != stream || r.URL.Query().Get("key") != "" || r.URL.Query().Get("unexpected") != "" {
					t.Error("wrong native path or client query forwarded", r.URL)
				}
				if r.Header.Get("X-Goog-Api-Key") != "private-upstream-key" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Api-Key") != "" || r.Header.Get("X-Goog-Api-Client") != "native-client" {
					t.Error("client credentials leaked or native header lost", r.Header)
				}
				raw, _ := io.ReadAll(r.Body)
				got, decodeErr := decodeJSON(raw)
				want, _ := decodeJSON([]byte(requestBody))
				if decodeErr != nil || !reflect.DeepEqual(got, want) {
					t.Error("native request changed", string(raw))
				}
				w.Header().Set("X-Request-ID", "upstream-id")
				if stream {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, geminiStreamForTest())
				} else {
					fmt.Fprint(w, jsonString(geminiReplyForTest()))
				}
			}))
			defer upstream.Close()
			base := upstream.URL
			if stream {
				base += "/v1beta"
			}
			channel := createChannel(t, h, cookie, "Gemini", base, "gemini")
			key := createGroup(t, h, cookie, []Channel{channel}, "priority")
			group := routingGroupForTest(t, a, &GroupRelayConfig{1, 1, 60, 0})
			if err := a.DB.Model(&group).Updates(map[string]any{"price_mode": "manual", "output_price_micros": 10_000_000, "pricing": jsonString(cacheTestPrice())}).Error; err != nil {
				t.Fatal(err)
			}
			path := "/v1beta/models/my-model:generateContent?key=" + key + "&unexpected=drop"
			if stream {
				path = "/v1beta/models/my-model:streamGenerateContent?alt=sse&unexpected=drop"
			}
			req := httptest.NewRequest("POST", path, strings.NewReader(requestBody))
			req.Header.Set("X-Goog-Api-Client", "native-client")
			if stream {
				req.Header.Set("X-Goog-Api-Key", key)
			}
			response := httptest.NewRecorder()
			h.ServeHTTP(response, req)
			if response.Code != 200 || response.Header().Get("X-Upstream-Request-ID") != "upstream-id" {
				t.Fatal(response.Code, response.Body.String())
			}
			if stream {
				if !strings.Contains(response.Body.String(), `"totalTokenCount":1120`) || !strings.Contains(response.Body.String(), "tool-signature") || strings.Contains(response.Body.String(), "[DONE]") || strings.Contains(response.Body.String(), `"model":`) {
					t.Fatal("stream content or final usage lost", response.Body.String())
				}
			} else {
				got, err := decodeJSON(response.Body.Bytes())
				want, _ := decodeJSON([]byte(jsonString(geminiReplyForTest())))
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatal("native response changed", response.Body.String())
				}
			}
			log := latestRequestForTest(t, a)
			if log.Status != 200 || log.Protocol != "gemini" || log.UpstreamProtocol != "gemini" || log.Model != "my-model" || log.InputTokens != 1020 || log.OutputTokens != 100 || log.CacheReadTokens != 600 || log.ReasoningTokens == nil || *log.ReasoningTokens != 30 || log.CostMicros != 1960 || log.FinishReason != "tool_calls" || log.ReasoningEffort != "HIGH" || stream != (log.FirstTokenMS != nil) {
				t.Fatalf("wrong native request accounting: %+v", log)
			}
			payload := a.finishedRequests[len(a.finishedRequests)-1].payload
			if strings.Contains(payload, key) || strings.Contains(payload, "ZGVtbw==") || !strings.Contains(payload, "input-signature") {
				t.Fatal("unsafe or incomplete request preview", payload)
			}
		})
	}
}

func TestGeminiStreamCompletionAndFailures(t *testing.T) {
	frame := func(data string) string { return "data: " + data + "\n\n" }
	content := frame(`{"candidates":[{"index":0,"content":{"parts":[{"text":"OK"}]}}]}`)
	finish := frame(`{"candidates":[{"index":0,"finishReason":"STOP"}]}`)
	for _, test := range []struct {
		name, data string
		success    bool
	}{
		{"valid with final usage", geminiStreamForTest(), true},
		{"blocked prompt", frame(`{"promptFeedback":{"blockReason":"SAFETY"}}`), true},
		{"blocked prompt with final usage", frame(`{"promptFeedback":{"blockReason":"SAFETY"}}`) + frame(`{"usageMetadata":{"promptTokenCount":10,"totalTokenCount":10}}`), true},
		{"missing finish", content, false},
		{"wrong terminator", content + frame("[DONE]"), false},
		{"invalid JSON", frame("{"), false},
		{"empty stream", "", false},
		{"error after finish", content + finish + frame(`{"error":{"code":500,"message":"failed"}}`), false},
		{"unfinished second candidate", content + frame(`{"candidates":[{"index":1,"content":{"parts":[{"text":"other"}]}}]}`) + finish, false},
		{"all candidates finished", content + frame(`{"candidates":[{"index":1,"finishReason":"MAX_TOKENS"}]}`) + finish, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			writer := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(writer)
			c.Request = httptest.NewRequest("POST", "/v1beta/models/test:streamGenerateContent", nil)
			response := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(test.data))}
			result, err := (&App{}).pipeStream(c, response, "gemini", "gemini", "alias", false, nil)
			if (err == nil) != test.success {
				t.Fatalf("completion=%t, want %t: %v %+v", err == nil, test.success, err, result)
			}
			if test.name == "valid with final usage" && (result.Input != 1020 || result.Output != 100) {
				t.Fatal("stopped before final usage", result)
			}
			if test.name == "all candidates finished" && result.Finish != "multiple" {
				t.Fatal("mixed candidate finish reasons lost", result)
			}
		})
	}
	for _, raw := range []string{`{}`, `{"candidates":[]}`, `{"candidates":[{}]}`, `{"candidates":[{"finishReason":"FINISH_REASON_UNSPECIFIED"}]}`, `{"candidates":[{"content":{"parts":[{"text":"unfinished"}]}},{"finishReason":"STOP"}]}`} {
		value, _ := decodeJSON([]byte(raw))
		if err := validateCompletion(obj(value), "gemini"); err == nil {
			t.Fatal("incomplete native response accepted", raw)
		}
	}
	signature := sseEvent{Data: `{"candidates":[{"content":{"parts":[{"thoughtSignature":"opaque"}]}}]}`}
	if !streamEventStartsOutput(signature, "gemini") || streamEventHasOutput(signature, "gemini") {
		t.Fatal("signature must be forwarded without counting as visible content")
	}
	for _, data := range []string{
		`{"promptFeedback":{"blockReason":"BLOCK_REASON_UNSPECIFIED","safetyRatings":[]}}`,
		`{"candidates":[{"finishReason":"FINISH_REASON_UNSPECIFIED","content":{"role":"model","parts":[]}}]}`,
		`{"usageMetadata":{"promptTokenCount":10}}`,
	} {
		if streamEventStartsOutput(sseEvent{Data: data}, "gemini") {
			t.Fatal("native metadata preface disabled first-output protection", data)
		}
	}
}

func TestGeminiDiscoveryModelTestingAndProtocolConfiguration(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	var repeatToken atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Goog-Api-Key") != "private-upstream-key" || r.Header.Get("Authorization") != "" {
			t.Error("wrong Gemini discovery/test authentication")
		}
		if r.URL.Path == "/v1beta/models" {
			if r.URL.Query().Get("pageSize") != "1000" {
				t.Error("native pagination missing")
			}
			if r.URL.Query().Get("pageToken") == "" || repeatToken.Load() {
				fmt.Fprint(w, `{"models":[{"name":"models/gemini-text","supportedGenerationMethods":["generateContent"]},{"name":"models/embedding","supportedGenerationMethods":["embedContent"]}],"nextPageToken":"second"}`)
			} else {
				fmt.Fprint(w, `{"models":[{"name":"models/gemini-text"},{"name":"models/gemini-other","supportedGenerationMethods":["generateContent"]}]}`)
			}
			return
		}
		var body object
		var result completion
		if json.NewDecoder(r.Body).Decode(&body) != nil || integer(obj(body["generationConfig"])["maxOutputTokens"]) != 512 || result.modelTestText(object{"candidates": []any{object{"content": array(body["contents"])[0]}}}, "gemini", nil) != "OK?" || body["model"] != nil || body["stream"] != nil {
			t.Error("invalid native model test request", body)
		}
		if r.URL.Path == "/v1beta/models/gemini-text:streamGenerateContent" && r.URL.Query().Get("alt") == "sse" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, geminiStreamForTest())
		} else if r.URL.Path == "/v1beta/models/gemini-text:generateContent" {
			fmt.Fprint(w, jsonString(geminiReplyForTest()))
		} else {
			t.Error("wrong native test endpoint", r.URL)
		}
	}))
	defer upstream.Close()
	channel := createChannel(t, h, cookie, "Gemini", upstream.URL+"/v1beta", "gemini")
	response := call(h, "POST", fmt.Sprintf("/api/channels/%d/models", channel.ID), "", cookie)
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	var saved Channel
	if err := a.DB.First(&saved, channel.ID).Error; err != nil || saved.Models != `["gemini-text","gemini-other"]` {
		t.Fatal("pagination, deduplication or generation-method filter failed", saved.Models, err)
	}
	for _, stream := range []bool{false, true} {
		result := runModelTest(t, h, cookie, channel, object{"protocol": "gemini", "model": "gemini-text", "prompt": "OK?", "max_tokens": 512, "stream": stream})
		if !result.Success || result.Text != "OK" || result.InputTokens == nil || *result.InputTokens != 1020 || result.OutputTokens == nil || *result.OutputTokens != 100 || result.CacheRead == nil || *result.CacheRead != 600 || stream != (result.FirstTokenMS != nil) {
			t.Fatalf("native model test failed: %+v", result)
		}
	}
	repeatToken.Store(true)
	if _, err := a.fetchModels(context.Background(), channel, "gemini", "private-upstream-key"); err == nil {
		t.Fatal("repeated pagination token accepted")
	}
	protocols := []string{"openai", "responses", "anthropic", "gemini"}
	channel = createMultiProtocolChannel(t, h, cookie, upstream.URL, protocols)
	response = call(h, "POST", "/api/channels/batch", jsonString(channelBatchInput{IDs: []uint{channel.ID}, Action: "protocols", Protocols: protocols}), cookie)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"success":true`) {
		t.Fatal("four-protocol batch edit failed", response.Body.String())
	}
	_, doc := exportTransferForTest(t, a, []string{"channels"}, true)
	if err := doc.validate(); err != nil {
		t.Fatal("Gemini configuration export/import validation failed", err)
	}
	for _, protocol := range protocols[:3] {
		if _, err := convertRequest(object{}, protocol, "gemini"); err == nil {
			t.Fatal("unsupported conversion to Gemini accepted", protocol)
		}
		if _, err := convertRequest(object{}, "gemini", protocol); err == nil {
			t.Fatal("unsupported conversion from Gemini accepted", protocol)
		}
	}
}

func TestGeminiRoutingAuthenticationAndFailureBoundary(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	var wrongCalls, failedCalls, backupCalls atomic.Int32
	var streamFailure atomic.Bool
	wrong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wrongCalls.Add(1)
		t.Error("incompatible channel called")
	}))
	defer wrong.Close()
	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failedCalls.Add(1)
		if streamFailure.Load() {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"partial\"}]}}]}\n\n")
		} else {
			w.WriteHeader(503)
		}
	}))
	defer failed.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		fmt.Fprint(w, jsonString(geminiReplyForTest()))
	}))
	defer backup.Close()
	channels := []Channel{
		createChannel(t, h, cookie, "incompatible", wrong.URL, "openai"),
		createChannel(t, h, cookie, "failing", failed.URL, "gemini"),
		createChannel(t, h, cookie, "backup", backup.URL, "gemini"),
	}
	key := createGroup(t, h, cookie, channels, "priority")
	routingGroupForTest(t, a, &GroupRelayConfig{1, 1, 60, 0})
	body := `{"contents":[{"parts":[{"text":"hi"}]}]}`
	response := call(h, "POST", "/v1beta/models/my-model:generateContent", body, key)
	if response.Code != 200 || failedCalls.Load() != 1 || backupCalls.Load() != 1 || wrongCalls.Load() != 0 || latestRequestForTest(t, a).Attempts != 2 {
		t.Fatal("native failover did not reuse routing", response.Body.String())
	}
	for _, mode := range []string{"bearer", "header", "query"} {
		req := httptest.NewRequest("GET", "/v1beta/models", nil)
		switch mode {
		case "bearer":
			req.Header.Set("Authorization", "Bearer "+key)
		case "header":
			req.Header.Set("x-goog-api-key", key)
		case "query":
			req.URL.RawQuery = "key=" + key
		}
		writer := httptest.NewRecorder()
		h.ServeHTTP(writer, req)
		if writer.Code != 200 || !strings.Contains(writer.Body.String(), `"name":"models/my-model"`) || strings.Contains(writer.Body.String(), `"data":`) {
			t.Fatal("native model listing or authentication failed", mode, writer.Body.String())
		}
	}
	streamFailure.Store(true)
	group := routingGroupForTest(t, a, &GroupRelayConfig{1, 1, 60, 0})
	group.Strategy, group.ActiveRouteID = "manual", group.Routes[1].ID
	a.mu.Lock()
	delete(a.routeHealth, group.Routes[1].ID)
	a.mu.Unlock()
	if err := a.DB.Omit("Routes").Save(&group).Error; err != nil {
		t.Fatal(err)
	}
	response = call(h, "POST", "/v1beta/models/my-model:streamGenerateContent?alt=sse", body, key)
	if !strings.Contains(response.Body.String(), "partial") || !strings.Contains(response.Body.String(), `"code":502`) || latestRequestForTest(t, a).Status != 502 || backupCalls.Load() != 1 {
		t.Fatal("partial native stream replayed or marked successful", response.Body.String())
	}
	if err := a.DB.Model(&APIKey{}).Where("digest = ?", digest(key)).Update("allowed_models", `["other-model"]`).Error; err != nil {
		t.Fatal(err)
	}
	response = call(h, "POST", "/v1beta/models/my-model:generateContent", body, key)
	if response.Code != 403 || !strings.Contains(response.Body.String(), `"code":403`) || failedCalls.Load() != 2 {
		t.Fatal("native model permission bypassed", response.Body.String())
	}
	response = call(h, "GET", "/v1beta/models", "", "")
	if response.Code != 401 || !strings.Contains(response.Body.String(), `"code":401`) {
		t.Fatal("native unauthenticated request accepted", response.Body.String())
	}
}
