package app

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestResponsesRefusalStreamMatchesNonStreaming(t *testing.T) {
	const completed = `{"id":"resp_1","object":"response","status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"demo-refusal"}]}]}`
	body, err := decodeJSON([]byte(completed))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := parseCompletion(obj(body), "responses")
	if err != nil || plain.Text != "demo-refusal" {
		t.Fatalf("non-streaming refusal: %q, %v", plain.Text, err)
	}
	stream := "data: " + strings.Join([]string{
		`{"type":"response.refusal.delta","delta":"demo-refusal"}`,
		`{"type":"response.refusal.done","refusal":"demo-refusal"}`,
		`{"type":"response.completed","response":` + completed + `}`,
	}, "\n\ndata: ") + "\n\n"
	for _, protocol := range []string{"openai", "anthropic"} {
		output := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(output)
		c.Request = httptest.NewRequest("POST", requestPath(protocol), nil)
		resp := &http.Response{Body: io.NopCloser(strings.NewReader(stream))}
		_, err := (&App{}).pipeStream(c, resp, "responses", protocol, "alias", false, nil)
		if err != nil || strings.Count(output.Body.String(), plain.Text) != 1 {
			t.Errorf("%s refusal lost or repeated: %s, %v", protocol, output.Body.String(), err)
		}
	}
}

func TestResponsesTerminalSnapshotsAreConverted(t *testing.T) {
	for _, test := range []struct {
		name, frame, text string
	}{
		{"text done", "event: response.output_text.done\ndata: {\"text\":\"done text\"}\n\n", "done text"},
		{"refusal done", "event: response.refusal.done\ndata: {\"refusal\":\"blocked\"}\n\n", "blocked"},
		{"completed snapshot", "event: response.completed\ndata: {\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"snapshot\"}]}]}}\n\n", "snapshot"},
		{"multiple snapshots", `event: response.output_text.delta
data: {"delta":"你"}

event: response.content_part.done
data: {"part":{"type":"output_text","text":"你好"}}

event: response.output_item.done
data: {"item":{"type":"message","content":[{"type":"output_text","text":"你好"},{"type":"refusal","refusal":"拒绝"}]}}

event: response.completed
data: {"response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"你好"},{"type":"refusal","refusal":"拒绝"}]},{"type":"message","content":[{"type":"output_text","text":"结束"}]}]}}

`, "你好拒绝结束"},
		{"done snapshot", `event: response.done
data: {"response":{"status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"final refusal"}]}]}}

`, "final refusal"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stream := test.frame
			if !strings.Contains(stream, "response.completed") && !strings.Contains(stream, "response.done") {
				stream += "event: response.completed\ndata: {\"response\":{\"status\":\"completed\"}}\n\n"
			}
			output := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(output)
			c.Request = httptest.NewRequest("POST", requestPath("openai"), nil)
			resp := &http.Response{Body: io.NopCloser(strings.NewReader(stream))}
			result, err := (&App{}).pipeStream(c, resp, "responses", "openai", "alias", false, nil)
			if err != nil || result.Text != test.text || !strings.Contains(output.Body.String(), "[DONE]") {
				t.Fatalf("terminal snapshot lost during conversion: result=%+v body=%s err=%v", result, output.Body.String(), err)
			}
		})
	}
}

func TestOpenAIUsagePrefaceIsFilteredWhenNotRequested(t *testing.T) {
	stream := "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":99,\"completion_tokens\":1}}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}],\"usage\":null}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}],\"usage\":{\"completion_tokens\":2}}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"
	output := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(output)
	c.Request = httptest.NewRequest("POST", requestPath("openai"), nil)
	resp := &http.Response{Body: io.NopCloser(strings.NewReader(stream))}
	result, err := (&App{}).pipeStream(c, resp, "openai", "openai", "alias", false, nil)
	body := output.Body.String()
	if err != nil || result.Input != 99 || result.Output != 2 || strings.Contains(body, `"usage"`) || !strings.Contains(body, "hello") || !strings.Contains(body, `"role":"assistant"`) || !strings.Contains(body, "[DONE]") {
		t.Fatalf("unrequested usage preface was forwarded: body=%s err=%v", output.Body.String(), err)
	}
}

func TestOpenAIUsageFilterKeepsExtensionFrames(t *testing.T) {
	stream := "data: {\"choices\":[],\"citations\":[\"source\"],\"usage\":{\"prompt_tokens\":99}}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: [DONE]\n\n"
	output := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(output)
	c.Request = httptest.NewRequest("POST", requestPath("openai"), nil)
	resp := &http.Response{Body: io.NopCloser(strings.NewReader(stream))}
	_, err := (&App{}).pipeStream(c, resp, "openai", "openai", "alias", false, nil)
	if err != nil || !strings.Contains(output.Body.String(), "citations") || !strings.Contains(output.Body.String(), "source") || strings.Contains(output.Body.String(), `"prompt_tokens":99`) {
		t.Fatalf("usage filter lost extension data or leaked usage: body=%s err=%v", output.Body.String(), err)
	}
}

func TestResponsesTailToolSnapshotsCompleteConvertedCalls(t *testing.T) {
	const item = `{"type":"function_call","call_id":"c_1","id":"fc_1","name":"weather","arguments":"{\"city\":\"Suzhou\"}"}`
	const final = `{"id":"resp_1","object":"response","status":"completed","output":[` + item + `]}`
	for _, test := range []struct {
		name, stream string
	}{
		{"output item done only", "data: " + `{"type":"response.output_item.done","output_index":0,"item":` + item + "}\n\ndata: " + `{"type":"response.completed","response":{"status":"completed"}}` + "\n\n"},
		{"completed only", "event: response.completed\ndata: {\"response\":" + final + "}\n\n"},
		{"arguments done", "event: response.output_item.added\ndata: {\"output_index\":0,\"item\":{\"id\":\"fc_1\",\"type\":\"function_call\",\"name\":\"weather\",\"call_id\":\"c_1\",\"arguments\":\"\"}}\n\n" +
			"event: response.function_call_arguments.done\ndata: {\"output_index\":0,\"item_id\":\"fc_1\",\"arguments\":\"{\\\"city\\\":\\\"Suzhou\\\"}\"}\n\n" +
			"event: response.output_item.done\ndata: {\"output_index\":0,\"item\":" + item + "}\n\n" +
			"event: response.completed\ndata: {\"response\":" + final + "}\n\n"},
		{"delta and final snapshot", "event: response.output_item.added\ndata: {\"output_index\":0,\"item\":{\"id\":\"fc_1\",\"type\":\"function_call\",\"name\":\"weather\",\"call_id\":\"c_1\",\"arguments\":\"\"}}\n\n" +
			"event: response.function_call_arguments.delta\ndata: {\"output_index\":0,\"delta\":\"{\\\"city\\\":\\\"Suzhou\\\"}\"}\n\n" +
			"event: response.completed\ndata: {\"response\":" + final + "}\n\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, protocol := range []string{"openai", "anthropic"} {
				output := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(output)
				c.Request = httptest.NewRequest("POST", requestPath(protocol), nil)
				resp := &http.Response{Body: io.NopCloser(strings.NewReader(test.stream))}
				result, err := (&App{}).pipeStream(c, resp, "responses", protocol, "alias", false, nil)
				if err != nil || len(result.Tools) != 1 || result.Tools[0].ID != "c_1" || result.Tools[0].Name != "weather" || result.Tools[0].Arguments != `{"city":"Suzhou"}` || !strings.Contains(output.Body.String(), "weather") || !strings.Contains(output.Body.String(), "Suzhou") {
					t.Fatalf("%s tail tool snapshot lost or duplicated: result=%+v body=%s err=%v", protocol, result, output.Body.String(), err)
				}
			}
		})
	}
}

func TestResponsesToolSnapshotsMatchInterleavedCalls(t *testing.T) {
	stream := "data: " + strings.Join([]string{
		`{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"i1","call_id":"c1","name":"first"}}`,
		`{"type":"response.function_call_arguments.delta","output_index":1,"item_id":"i1","delta":"{\"x\":"}`,
		`{"type":"response.function_call_arguments.done","output_index":2,"item_id":"i2","arguments":"{\"y\":2}"}`,
		`{"type":"response.output_item.done","output_index":2,"item":{"type":"function_call","id":"i2","call_id":"c2","name":"second"}}`,
		`{"type":"response.completed","response":{"output":[{"type":"function_call","call_id":"c1","name":"first","arguments":"{\"x\":1}"},{"type":"function_call","call_id":"c2","name":"second","arguments":"{\"y\":2}"}]}}`,
	}, "\n\ndata: ") + "\n\n"
	output := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(output)
	c.Request = httptest.NewRequest("POST", requestPath("openai"), nil)
	result, err := (&App{}).pipeStream(c, &http.Response{Body: io.NopCloser(strings.NewReader(stream))}, "responses", "openai", "alias", false, nil)
	if err != nil || len(result.Tools) != 2 || result.Tools[0] != (toolCall{"c1", "first", `{"x":1}`}) || result.Tools[1] != (toolCall{"c2", "second", `{"y":2}`}) {
		t.Fatalf("interleaved tool calls lost or duplicated: %+v err=%v body=%s", result.Tools, err, output.Body.String())
	}
}

func TestResponsesIncompleteToolFailsConversion(t *testing.T) {
	var result completion
	if _, _, err := inspectEvent(sseEvent{Data: `{"type":"response.function_call_arguments.done","item_id":"i1","name":"first","arguments":"{}"}`}, "responses", &result, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := inspectEvent(sseEvent{Data: `{"type":"response.completed","response":{"status":"completed"}}`}, "responses", &result, true); err == nil {
		t.Fatal("missing tool call ID was silently dropped")
	}
}

func TestAnthropicStreamStartPreservesPartialUsage(t *testing.T) {
	stream := "data: " + `{"choices":[{"delta":{"content":"hello"}}],"usage":{"prompt_tokens":12}}` + "\n\ndata: [DONE]\n\n"
	output := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(output)
	c.Request = httptest.NewRequest("POST", requestPath("anthropic"), nil)
	resp := &http.Response{Body: io.NopCloser(strings.NewReader(stream))}
	if _, err := (&App{}).pipeStream(c, resp, "openai", "anthropic", "alias", false, nil); err != nil {
		t.Fatal(err)
	}
	event, err := readEvent(bufio.NewScanner(output.Body))
	if err != nil || event.Event != "message_start" || !strings.Contains(event.Data, `"input_tokens":12`) || strings.Contains(event.Data, `"output_tokens"`) {
		t.Fatalf("unexpected converted first frame: %+v err=%v", event, err)
	}
}

func TestStreamEventNameAndCompleteOutputDetection(t *testing.T) {
	for _, test := range []struct {
		name, protocol, event, data string
		output                      bool
	}{
		{"text delta", "responses", "response.output_text.delta", `{"delta":"hello"}`, true},
		{"reasoning delta", "responses", "response.reasoning_summary_text.delta", `{"delta":"thinking"}`, true},
		{"text snapshot", "responses", "response.output_text.done", `{"text":"hello"}`, true},
		{"tool snapshot", "responses", "response.function_call_arguments.done", `{"arguments":"{}"}`, true},
		{"content part", "responses", "response.content_part.added", `{"part":{"type":"output_text","text":"hello"}}`, true},
		{"message snapshot", "responses", "response.output_item.done", `{"item":{"type":"message","content":[{"type":"output_text","text":"hello"}]}}`, true},
		{"reasoning snapshot", "responses", "response.output_item.done", `{"item":{"type":"reasoning","summary":[{"type":"summary_text","text":"thinking"}]}}`, true},
		{"anthropic delta", "anthropic", "content_block_delta", `{"delta":{"type":"text_delta","text":"hello"}}`, true},
		{"anthropic tool", "anthropic", "content_block_start", `{"content_block":{"type":"tool_use","name":"search"}}`, true},
		{"metadata", "responses", "response.in_progress", `{"response":{"id":"r"}}`, false},
		{"empty delta", "responses", "response.output_text.delta", `{"delta":""}`, false},
		{"empty message", "responses", "response.output_item.added", `{"item":{"type":"message","content":[]}}`, false},
		{"body type wins", "responses", "response.output_text.delta", `{"type":"response.in_progress","delta":"metadata"}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := streamEventHasOutput(sseEvent{Event: test.event, Data: test.data}, test.protocol); got != test.output {
				t.Fatalf("output detection = %v, want %v", got, test.output)
			}
		})
	}
}

func TestGatewaySSEEventNames(t *testing.T) {
	for _, from := range []string{"responses", "anthropic"} {
		for _, to := range []string{from, "openai"} {
			t.Run(from+"/"+to, func(t *testing.T) {
				a := testApp(t)
				h := a.Router()
				cookie := loginForTest(t, h)
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					scanner := bufio.NewScanner(strings.NewReader(streamFixture(from)))
					for {
						event, err := readEvent(scanner)
						if err == io.EOF {
							return
						}
						if err != nil {
							t.Error(err)
							return
						}
						value, _ := decodeJSON([]byte(event.Data))
						body := obj(value)
						kind := str(body["type"])
						delete(body, "type")
						if err := writeFrame(w, kind, jsonString(body)); err != nil {
							return
						}
					}
				}))
				defer upstream.Close()
				channel := createChannel(t, h, cookie, "event-names", upstream.URL, from)
				token := createGroup(t, h, cookie, []Channel{channel}, "priority")
				body := object{"model": "my-model", "stream": true, "messages": []any{object{"role": "user", "content": "hello"}}}
				if to == "responses" {
					delete(body, "messages")
					body["input"] = "hello"
				}
				if to == "anthropic" {
					body["max_tokens"] = 100
				}
				response := call(h, "POST", requestPath(to), jsonString(body), token)
				log := latestRequestForTest(t, a)
				if response.Code != 200 || log.Status != 200 || log.Attempts != 1 || log.FirstTokenMS == nil || log.InputTokens != 12 || log.OutputTokens != 7 || !strings.Contains(response.Body.String(), "你好") {
					t.Fatalf("event-only type lost content, completion, timing or usage: status=%d log=%+v body=%s", response.Code, log, response.Body.String())
				}
			})
		}
	}
}

func TestGatewaySSEPrefaceKeepsChannel(t *testing.T) {
	for _, limit := range []string{"count", "bytes"} {
		for _, to := range []string{"responses", "openai"} {
			t.Run(limit+"/"+to, func(t *testing.T) {
				a := testApp(t)
				h := a.Router()
				cookie := loginForTest(t, h)
				count, padding := 1280, ""
				if limit == "bytes" {
					count, padding = 24, strings.Repeat("x", 64<<10)
				}
				var primaryCalls, backupCalls atomic.Int32
				primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					primaryCalls.Add(1)
					w.Header().Set("Content-Type", "text/event-stream")
					for i := range count {
						if err := writeFrame(w, "response.in_progress", jsonString(object{"type": "response.in_progress", "sequence_number": i, "padding": padding})); err != nil {
							return
						}
					}
					fmt.Fprint(w, streamFixture("responses"))
				}))
				defer primary.Close()
				backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					backupCalls.Add(1)
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, streamFixture("responses"))
				}))
				defer backup.Close()
				channel := createChannel(t, h, cookie, "primary", primary.URL, "responses")
				token := createGroup(t, h, cookie, []Channel{channel, createChannel(t, h, cookie, "backup", backup.URL, "responses")}, "priority")
				body := object{"model": "my-model", "stream": true, "messages": []any{object{"role": "user", "content": "hello"}}}
				if to == "responses" {
					delete(body, "messages")
					body["input"] = "hello"
				}
				for request := range 2 {
					response := call(h, "POST", requestPath(to), jsonString(body), token)
					log := latestRequestForTest(t, a)
					if response.Code != 200 || log.Status != 200 || log.Attempts != 1 || log.ChannelID != channel.ID || log.FirstTokenMS == nil || log.InputTokens != 12 || log.OutputTokens != 7 || backupCalls.Load() != 0 {
						t.Fatalf("preface caused failure or failover: request=%d status=%d log=%+v backup_calls=%d", request, response.Code, log, backupCalls.Load())
					}
					if to == "responses" {
						scanner := bufio.NewScanner(strings.NewReader(response.Body.String()))
						scanner.Buffer(make([]byte, 4096), 4<<20)
						for i := range count {
							event, err := readEvent(scanner)
							value, _ := decodeJSON([]byte(event.Data))
							if err != nil || event.Event != "response.in_progress" || integer(obj(value)["sequence_number"]) != int64(i) {
								t.Fatalf("preface event %d was lost or reordered: %v", i, err)
							}
						}
					}
				}
				if primaryCalls.Load() != 2 {
					t.Fatal("next request did not retain the primary channel")
				}
			})
		}
	}
}

func TestGatewaySSELocalConversionFailureKeepsChannel(t *testing.T) {
	for _, test := range []struct{ name, protocol, bad string }{
		{"multiple choices", "openai", `{"choices":[{"index":1,"delta":{"content":"extra"}}]}`},
		{"reasoning", "openai", `{"choices":[{"index":0,"delta":{"reasoning_content":"thinking"}}]}`},
		{"thinking block", "anthropic", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"thinking"}}`},
		{"thinking delta", "anthropic", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"thinking"}}`},
		{"native reasoning item", "responses", `{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"reasoning"}}`},
	} {
		for _, committed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/committed=%v", test.name, committed), func(t *testing.T) {
				a := testApp(t)
				h := a.Router()
				cookie := loginForTest(t, h)
				var primaryCalls, backupCalls atomic.Int32
				primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					primaryCalls.Add(1)
					w.Header().Set("Content-Type", "text/event-stream")
					if committed {
						first := map[string]string{"openai": `{"choices":[{"index":0,"delta":{"content":"first"}}]}`, "anthropic": `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"first"}}`, "responses": `{"type":"response.output_text.delta","delta":"first"}`}
						_ = writeFrame(w, "", first[test.protocol])
					}
					_ = writeFrame(w, "", test.bad)
					fmt.Fprint(w, streamFixture(test.protocol))
				}))
				defer primary.Close()
				backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					backupCalls.Add(1)
					fmt.Fprint(w, streamFixture(test.protocol))
				}))
				defer backup.Close()
				channel := createChannel(t, h, cookie, "native-primary", primary.URL, test.protocol)
				token := createGroup(t, h, cookie, []Channel{channel, createChannel(t, h, cookie, "backup", backup.URL, test.protocol)}, "priority")
				body := object{"model": "my-model", "stream": true, "messages": []any{object{"role": "user", "content": "hello"}}}
				to := "openai"
				if test.protocol == "openai" {
					to = "responses"
					delete(body, "messages")
					body["input"] = "hello"
				}
				response := call(h, "POST", requestPath(to), jsonString(body), token)
				log := latestRequestForTest(t, a)
				if log.Status != 500 || log.Attempts != 1 || backupCalls.Load() != 0 || !strings.Contains(response.Body.String(), "ledgergate_error") {
					t.Fatalf("local conversion was treated as upstream failure: log=%+v body=%s", log, response.Body.String())
				}
				if _, cooled := a.health[channel.ID]; cooled {
					t.Fatal("local conversion error cooled a healthy channel")
				}
				delete(body, "input")
				body["messages"] = []any{object{"role": "user", "content": "hello"}}
				if test.protocol == "responses" {
					delete(body, "messages")
					body["input"] = "hello"
				}
				if test.protocol == "anthropic" {
					body["max_tokens"] = 100
				}
				response = call(h, "POST", requestPath(test.protocol), jsonString(body), token)
				log = latestRequestForTest(t, a)
				if response.Code != 200 || log.Status != 200 || log.ChannelID != channel.ID || primaryCalls.Load() != 2 || backupCalls.Load() != 0 {
					t.Fatalf("native request was diverted after a local conversion error: %+v", log)
				}
			})
		}
	}
}

func TestGatewaySSEPrefaceKeepsTimeoutAndNoReplay(t *testing.T) {
	for _, mode := range []string{"failure", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			a := testApp(t)
			h := a.Router()
			cookie := loginForTest(t, h)
			updateRuntimeSettingForTest(t, a, object{"first_output_seconds": 1})
			var primaryCalls, backupCalls atomic.Int32
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				if primaryCalls.Add(1) > 1 {
					fmt.Fprint(w, streamFixture("responses"))
					return
				}
				for range 1280 {
					if err := writeFrame(w, "response.in_progress", `{"type":"response.in_progress"}`); err != nil {
						return
					}
				}
				if mode == "failure" {
					_ = writeFrame(w, "response.failed", `{"response":{"error":{"message":"unavailable"}}}`)
					return
				}
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer primary.Close()
			backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				backupCalls.Add(1)
				fmt.Fprint(w, streamFixture("responses"))
			}))
			defer backup.Close()
			channel := createChannel(t, h, cookie, "primary", primary.URL, "responses")
			token := createGroup(t, h, cookie, []Channel{channel, createChannel(t, h, cookie, "backup", backup.URL, "responses")}, "priority")
			body := `{"model":"my-model","stream":true,"input":"hello"}`
			response := call(h, "POST", "/v1/responses", body, token)
			log := latestRequestForTest(t, a)
			message := "上游在流中报告错误"
			if mode == "timeout" {
				message = errFirstOutput.Error()
			}
			if log.Status != 502 || log.Attempts != 1 || log.FirstTokenMS != nil || backupCalls.Load() != 0 || !strings.Contains(response.Body.String(), message) {
				t.Fatalf("preface disabled protection or replayed output: %+v backup_calls=%d", log, backupCalls.Load())
			}
			if len(a.health) != 0 || len(a.routeHealth) != 0 {
				t.Fatal("committed preface failure cooled the upstream")
			}
			response = call(h, "POST", "/v1/responses", body, token)
			log = latestRequestForTest(t, a)
			if response.Code != 200 || log.Status != 200 || log.Attempts != 1 || log.ChannelID != channel.ID || primaryCalls.Load() != 2 || backupCalls.Load() != 0 {
				t.Fatalf("next request switched after a committed preface failure: %+v primary=%d backup=%d", log, primaryCalls.Load(), backupCalls.Load())
			}
		})
	}
}

func TestGatewaySSELocalSizeLimitKeepsChannel(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	var primaryCalls, backupCalls atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if primaryCalls.Add(1) == 1 {
			_ = writeFrame(w, "response.in_progress", jsonString(object{"type": "response.in_progress", "padding": strings.Repeat("x", 5<<20)}))
			return
		}
		fmt.Fprint(w, streamFixture("responses"))
	}))
	defer primary.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		fmt.Fprint(w, streamFixture("responses"))
	}))
	defer backup.Close()
	channel := createChannel(t, h, cookie, "primary", primary.URL, "responses")
	token := createGroup(t, h, cookie, []Channel{channel, createChannel(t, h, cookie, "backup", backup.URL, "responses")}, "priority")
	for _, status := range []int{500, 200} {
		response := call(h, "POST", "/v1/responses", `{"model":"my-model","stream":true,"input":"hello"}`, token)
		log := latestRequestForTest(t, a)
		if response.Code != status || log.Status != status || log.Attempts != 1 || log.ChannelID != channel.ID || backupCalls.Load() != 0 {
			t.Fatalf("size limit caused failover or cooldown: %+v backup_calls=%d", log, backupCalls.Load())
		}
		if status == 500 && !strings.Contains(response.Body.String(), "ledgergate_error") {
			t.Fatal("local size limit was reported as an upstream error")
		}
	}
}
