package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestGatewayHTTPErrorPreservesKnownUsage(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	var complete atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		usage := `"prompt_tokens":99`
		if complete.Load() {
			usage += `,"completion_tokens":10`
		}
		fmt.Fprintf(w, `{"error":{"message":"bad request"},"usage":{%s}}`, usage)
	}))
	defer upstream.Close()
	channel := createChannel(t, h, cookie, "http-error-usage", upstream.URL, "openai")
	token := createGroup(t, h, cookie, []Channel{channel}, "priority")

	for _, test := range []struct {
		complete bool
		wantOut  int64
		warning  bool
	}{{false, 0, true}, {true, 10, false}} {
		complete.Store(test.complete)
		response := call(h, "POST", "/v1/chat/completions", `{"model":"my-model","messages":[{"role":"user","content":"hello"}]}`, token)
		log := latestRequestForTest(t, a)
		if response.Code != http.StatusBadRequest || log.Status != http.StatusBadRequest || !log.InputRecorded || log.OutputRecorded != test.complete || !log.UsageRecorded || log.InputTokens != 99 || log.OutputTokens != test.wantOut || (log.UsageWarning != "") != test.warning {
			t.Fatalf("HTTP error usage was lost or treated as complete: complete=%v status=%d log=%+v body=%s", test.complete, response.Code, log, response.Body.String())
		}
		if test.complete && (log.CostStatus != "estimated" || log.CostMicros != 278) {
			t.Fatalf("complete error usage was not priced: %+v", log)
		}
		if test.warning && (log.CostStatus != "unknown" || log.CostMicros != 0) {
			t.Fatalf("partial error usage was priced: %+v", log)
		}
	}
}

func TestModelTestHTTPErrorPreservesKnownUsage(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	var complete atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		usage := `"prompt_tokens":99`
		if complete.Load() {
			usage += `,"completion_tokens":0`
		}
		fmt.Fprintf(w, `{"error":{"message":"bad request"},"response":{"usage":{%s}}}`, usage)
	}))
	defer upstream.Close()
	channel := createChannel(t, h, cookie, "model-test-http-error-usage", upstream.URL, "openai")

	for _, test := range []struct {
		complete bool
		wantOut  int64
		warning  bool
	}{{false, 0, true}, {true, 0, false}} {
		complete.Store(test.complete)
		result := runModelTest(t, h, cookie, channel, object{"model": "model", "protocol": "openai", "prompt": "hello", "max_tokens": 64})
		log := latestRequestForTest(t, a)
		if result.Success || result.Status != http.StatusBadRequest || result.InputTokens == nil || *result.InputTokens != 99 || (result.OutputTokens != nil) != test.complete || (test.complete && *result.OutputTokens != test.wantOut) || (result.UsageWarning != "") != test.warning || log.InputTokens != 99 {
			t.Fatalf("model-test HTTP error usage was lost: complete=%v result=%+v log=%+v", test.complete, result, log)
		}
		if log.CostStatus != "unknown" || log.OutputRecorded != test.complete {
			t.Fatalf("model-test error usage incorrectly priced or lost: %+v", log)
		}
	}
}
