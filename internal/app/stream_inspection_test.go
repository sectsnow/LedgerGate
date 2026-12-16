package app

import (
	"testing"
	"time"
)

func TestInspectSSEEventMatchesPublicDetectors(t *testing.T) {
	for _, test := range []struct {
		protocol string
		event    sseEvent
	}{
		{"responses", sseEvent{Event: "response.output_text.delta", Data: `{"type":"response.output_text.delta","delta":"hello"}`}},
		{"responses", sseEvent{Event: "response.in_progress", Data: `{"type":"response.in_progress","response":{"id":"resp_1"}}`}},
		{"openai", sseEvent{Data: `{"choices":[{"delta":{"content":"hello"}}]}`}},
		{"anthropic", sseEvent{Event: "content_block_delta", Data: `{"delta":{"type":"text_delta","text":"hello"}}`}},
		{"gemini", sseEvent{Data: `{"candidates":[{"content":{"parts":[{"text":"hello"}]}}]}`}},
	} {
		t.Run(test.protocol+"/"+test.event.Event, func(t *testing.T) {
			var result completion
			got, err := inspectSSEEvent(test.event, test.protocol, &result, false)
			if err != nil {
				t.Fatal(err)
			}
			if got.HasOutput != streamEventHasOutput(test.event, test.protocol) || got.StartsOutput != streamEventStartsOutput(test.event, test.protocol) {
				t.Fatalf("inspection changed output detection: %+v", got)
			}
			var expected completion
			wantDeltas, wantDone, wantErr := inspectEvent(test.event, test.protocol, &expected, false)
			if wantErr != nil || got.Done != wantDone || len(got.Deltas) != len(wantDeltas) {
				t.Fatalf("inspection changed event parsing: got=%+v want=%v/%v/%v", got, wantDeltas, wantDone, wantErr)
			}
		})
	}
}

func BenchmarkSSEEventProcessing(b *testing.B) {
	event := sseEvent{Event: "response.output_text.delta", Data: `{"type":"response.output_text.delta","output_index":0,"delta":"hello world"}`}
	b.Run("repeated_decode", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var result completion
			_, _, _ = inspectEvent(event, "responses", &result, false)
			timing := requestTimings{}
			_ = timing.observe(event, "responses", time.Now())
			_ = streamEventHasOutput(event, "responses")
			_ = streamEventStartsOutput(event, "responses")
		}
	})
	b.Run("single_decode", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			var result completion
			inspection, _ := inspectSSEEvent(event, "responses", &result, false)
			timing := requestTimings{}
			_ = timing.observeInspection(event, "responses", time.Now(), inspection)
		}
	})
}
