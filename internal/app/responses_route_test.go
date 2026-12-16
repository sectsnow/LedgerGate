package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"
)

type completionResponseWriter struct {
	*httptest.ResponseRecorder
	after func()
}

func (w *completionResponseWriter) Flush() {
	w.ResponseRecorder.Flush()
	if strings.Contains(w.Body.String(), "event: response.completed") {
		w.after()
	}
}

func TestResponsesContinuationCanStartAsSoonAsCompletionArrives(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, `event: response.created
data: {"response":{"id":"resp_immediate"}}

event: response.completed
data: {"response":{"id":"resp_immediate","status":"completed","usage":{"input_tokens":1,"output_tokens":1}}}

`)
			return
		}
		_, _ = fmt.Fprint(w, `{"id":"resp_immediate_next","object":"response","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer upstream.Close()
	channel := createChannel(t, h, cookie, "original", upstream.URL, "responses")
	token := createGroup(t, h, cookie, []Channel{channel}, "priority")
	next := `{"model":"my-model","input":"next","previous_response_id":"resp_immediate"}`
	var continuationCode int
	w := &completionResponseWriter{ResponseRecorder: httptest.NewRecorder(), after: func() {
		continuationCode = call(h, "POST", "/v1/responses", next, token).Code
	}}
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"my-model","input":"first","stream":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(w, req)
	if w.Code != 200 || continuationCode != 200 || calls.Load() != 2 {
		t.Fatalf("immediate continuation failed: first=%d next=%d calls=%d body=%s", w.Code, continuationCode, calls.Load(), w.Body.String())
	}
	if err := a.cleanupHistory(t.Context(), time.Now().Add(responsesRouteTTL+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if w := call(h, "POST", "/v1/responses", next, token); w.Code != 409 || calls.Load() != 2 {
		t.Fatalf("expired response was forwarded after cleanup: status=%d calls=%d", w.Code, calls.Load())
	}
}

func TestResponsesRouteWriteFailureDoesNotReplayCompletedRequest(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	upstreamCancelled := make(chan struct{})
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_ = writeFrame(w, "response.completed", `{"response":{"id":"resp_finished","status":"completed"}}`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(upstreamCancelled)
	}))
	defer primary.Close()
	var replays atomic.Int32
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		replays.Add(1)
		http.Error(w, "unexpected replay", 400)
	}))
	defer backup.Close()
	channels := []Channel{createChannel(t, h, cookie, "first", primary.URL, "responses"), createChannel(t, h, cookie, "backup", backup.URL, "responses")}
	token := createGroup(t, h, cookie, channels, "weighted")
	if err := a.DB.Model(&Setting{}).Where("id = ?", 1).Update("stream_idle_seconds", 1).Error; err != nil {
		t.Fatal(err)
	}
	err := a.DB.Callback().Create().Before("gorm:create").Register("test:fail_responses_route", func(tx *gorm.DB) {
		if tx.Statement.Table != "responses_routes" {
			return
		}
		select {
		case <-upstreamCancelled:
		case <-time.After(5 * time.Second):
			t.Error("upstream cancellation was not observed")
		}
		tx.AddError(errors.New("injected route write failure"))
	})
	if err != nil {
		t.Fatal(err)
	}
	w := call(h, "POST", "/v1/responses", `{"model":"my-model","input":"first","stream":true}`, token)
	if w.Code != 500 || !strings.Contains(w.Body.String(), "保存 Responses 会话归属失败") || strings.Contains(w.Body.String(), "response.completed") || replays.Load() != 0 {
		t.Fatalf("route write failure replayed or exposed success: status=%d replays=%d body=%s", w.Code, replays.Load(), w.Body.String())
	}
}

func TestResponsesContinuationKeepsOriginalChannel(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	var firstCalls, backupCalls atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		firstCalls.Add(1)
		var body object
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if r.URL.Path != "/v1/responses" {
			t.Errorf("wrong upstream path %s", r.URL.Path)
		}
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "event: response.created\ndata: {\"response\":{\"id\":\"resp_stream\"}}\n\nevent: response.output_text.delta\ndata: {\"delta\":\"ok\"}\n\nevent: response.completed\ndata: {\"response\":{\"id\":\"resp_stream\",\"status\":\"completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
			return
		}
		_, _ = fmt.Fprint(w, `{"id":"resp_nonstream","conversation":{"id":"conv_1"},"object":"response","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer first.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		_, _ = fmt.Fprint(w, `{"id":"wrong","object":"response","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer backup.Close()
	channels := []Channel{createChannel(t, h, cookie, "first", first.URL, "responses"), createChannel(t, h, cookie, "backup", backup.URL, "responses")}
	token := createGroup(t, h, cookie, channels, "priority")
	request := func(body string) *httptest.ResponseRecorder {
		return call(h, "POST", "/v1/responses", body, token)
	}
	if got := request(`{"model":"my-model","input":"first"}`); got.Code != 200 {
		t.Fatalf("initial response failed: %d %s", got.Code, got.Body.String())
	}
	if got := request(`{"model":"my-model","input":"next","previous_response_id":"resp_nonstream","conversation":"conv_1"}`); got.Code != 200 {
		t.Fatalf("non-stream continuation failed: %d %s", got.Code, got.Body.String())
	}
	if got := request(`{"model":"my-model","input":"stream","conversation":"conv_1","stream":true}`); got.Code != 200 {
		t.Fatalf("stream request failed: %d %s", got.Code, got.Body.String())
	}
	if got := request(`{"model":"my-model","input":"after stream","previous_response_id":"resp_stream"}`); got.Code != 200 {
		t.Fatalf("stream response id was not mapped: %d %s", got.Code, got.Body.String())
	}
	if firstCalls.Load() != 4 || backupCalls.Load() != 0 {
		t.Fatalf("continuations switched channel: first=%d backup=%d", firstCalls.Load(), backupCalls.Load())
	}
}

func TestResponsesRouteIsolationAndExpiry(t *testing.T) {
	a := testApp(t)
	now := time.Now()
	channel := Channel{ID: 7, BaseURL: "https://upstream.invalid", APIKey: a.seal("secret"), Protocol: "responses"}
	item := candidate{Route: Route{Model: "upstream-model"}, Channel: channel}
	if err := saveResponsesRoute(a.DB, 1, "model-a", responsesRouteInput{}, completion{ID: "resp_secret"}, item, "responses", now.Add(-25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		key   uint
		model string
		want  error
	}{{1, "model-a", errResponsesRouteUnknown}, {2, "model-a", errResponsesRouteUnknown}, {1, "model-b", errResponsesRouteUnknown}} {
		_, err := lookupResponsesRoute(a.DB, test.key, test.model, responsesRouteInput{PreviousID: "resp_secret"}, now)
		if err != test.want {
			t.Fatalf("lookup key=%d model=%q err=%v, want %v", test.key, test.model, err, test.want)
		}
	}
}
