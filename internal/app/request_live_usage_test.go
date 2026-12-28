package app

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestLiveRequestUsageFields(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	log := RequestLog{RequestID: "req_live", MetricsVersion: 3, Stream: true}
	trace := a.beginRequestTrace(&log)
	check := func(input, output bool, in, out int64) {
		t.Helper()
		res := call(h, http.MethodGet, "/api/requests?page=1&page_size=20", "", cookie)
		var list struct {
			Items []RequestLog `json:"items"`
		}
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &list) != nil || len(list.Items) != 1 {
			t.Fatal(res.Code, res.Body.String())
		}
		detail, _ := historyDetailForTest(t, h, cookie, log.ID)
		for _, row := range []RequestLog{list.Items[0], detail} {
			if row.InputRecorded != input || row.OutputRecorded != output || row.InputTokens != in || row.OutputTokens != out || row.UsageWarning != "" || row.UsageRecorded != (input || output) {
				t.Fatalf("unexpected usage snapshot: %+v", row)
			}
		}
	}
	var result completion
	check(false, false, 0, 0)
	result.applyUsage(object{"usage": object{"prompt_tokens": 17}}, "openai")
	trace.usage(result)
	check(true, false, 17, 0)
	result.applyUsage(object{"usage": object{"completion_tokens": 0}}, "openai")
	trace.usage(result)
	check(true, true, 17, 0)
	trace.usage(completion{})
	check(false, false, 0, 0)
	var second completion
	second.applyUsage(object{"usage": object{"completion_tokens": 5}}, "openai")
	trace.usage(second)
	check(false, true, 0, 5)
}
