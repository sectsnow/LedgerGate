package app

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const requestBodyLimit = 256 << 10

func boundedDiagnostic(value string) string {
	if len(value) > 512 {
		return strings.ToValidUTF8(value[:512], "") + "…"
	}
	return value
}

type requestAttempt struct {
	CNYMicros         *int64   `json:"cny_micros,omitempty"`
	CNYRate           *float64 `json:"cny_rate,omitempty"`
	CNYStale          bool     `json:"cny_stale,omitempty"`
	groupID           uint
	accountID         uint
	AccountName       string `json:"account_name,omitempty"`
	currency          string
	ChannelID         uint      `json:"channel_id"`
	ChannelName       string    `json:"channel_name"`
	Model             string    `json:"model"`
	Protocol          string    `json:"protocol"`
	StartedAt         time.Time `json:"started_at"`
	DurationMS        int64     `json:"duration_ms"`
	Status            int       `json:"status"`
	Error             string    `json:"error"`
	Reason            string    `json:"reason"`
	UpstreamStatus    int       `json:"upstream_status"`
	UpstreamRequestID string    `json:"upstream_request_id"`
	FinishReason      string    `json:"finish_reason"`
	IncompleteReason  string    `json:"incomplete_reason"`
	UpstreamErrorKind string    `json:"upstream_error_kind,omitempty"`
	UpstreamErrorCode string    `json:"upstream_error_code,omitempty"`
	FirstTokenMS      *int64    `json:"first_token_ms,omitempty"`
	InputTokens       int64     `json:"input_tokens,omitempty"`
	OutputTokens      int64     `json:"output_tokens,omitempty"`
	CacheReadTokens   *int64    `json:"cache_read_tokens,omitempty"`
	CostMicros        *int64    `json:"cost_micros,omitempty"`
}

type requestPayload struct {
	Available         bool             `json:"available"`
	RequestBody       string           `json:"request_body"`
	ResponseBody      string           `json:"response_body"`
	RequestTruncated  bool             `json:"request_truncated"`
	ResponseTruncated bool             `json:"response_truncated"`
	Attempts          []requestAttempt `json:"attempts"`
}

type requestTrace struct {
	mu                sync.Mutex
	log               RequestLog
	requestBody       string
	requestTruncated  bool
	response          []byte
	responseTruncated bool
	attempts          []requestAttempt
}

func activeRequest(state string) bool { return state == "running" || state == "streaming" }

func requestState(log RequestLog) string {
	if log.State != "" {
		return log.State
	}
	if log.Status == 499 {
		return "cancelled"
	}
	if log.Status >= 400 {
		return "failed"
	}
	return "completed"
}

func (a *App) beginRequestTrace(log *RequestLog) *requestTrace {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nextRequestID++
	log.ID = a.nextRequestID
	if log.CreatedAt.IsZero() {
		log.CreatedAt = time.Now()
	}
	initial := *log
	initial.State, initial.Status = "running", 0
	t := &requestTrace{log: initial, attempts: []requestAttempt{}}
	if a.activeRequests == nil {
		a.activeRequests = map[uint]*requestTrace{}
	}
	a.activeRequests[initial.ID] = t
	return t
}

func (t *requestTrace) setRequest(log RequestLog, body object) {
	text, truncated := boundedLogJSON(body)
	t.mu.Lock()
	t.log.Model, t.log.Stream = log.Model, log.Stream
	t.requestBody, t.requestTruncated = text, truncated
	t.mu.Unlock()
}

func (a *App) traceAttempt(t *requestTrace, log RequestLog, groupID uint, accountID uint, rate requestRate, started time.Time) {
	t.mu.Lock()
	firstByte := t.log.FirstByteMS
	t.log = log
	t.log.State, t.log.Status, t.log.Error, t.log.FirstByteMS = "running", 0, "", firstByte
	t.attempts = append(t.attempts, requestAttempt{groupID: groupID, accountID: accountID, AccountName: log.AccountName, currency: strings.ToUpper(strings.TrimSpace(rate.Currency)), CNYRate: rate.CNYRate, CNYStale: rate.CNYStale, ChannelID: log.ChannelID, ChannelName: log.ChannelName, Model: log.UpstreamModel, Protocol: log.UpstreamProtocol, StartedAt: started, Reason: log.RoutingReason})
	t.mu.Unlock()
}

func (t *requestTrace) waitForRoute(log *RequestLog, reason string, until time.Time) {
	log.RoutingReason, log.RetryAt = reason, &until
	t.mu.Lock()
	t.log.RoutingReason, t.log.RetryAt = reason, &until
	t.log.State, t.log.Status, t.log.Error = "running", 0, ""
	t.mu.Unlock()
}

func (t *requestTrace) endAttempt(status int, message string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.attempts) == 0 {
		return
	}
	last := &t.attempts[len(t.attempts)-1]
	if last.Status != 0 {
		return
	}
	last.Status, last.Error, last.DurationMS = status, message, time.Since(last.StartedAt).Milliseconds()
}

func (t *requestTrace) attemptResponse(response *http.Response) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.attempts) == 0 {
		return
	}
	last := &t.attempts[len(t.attempts)-1]
	last.UpstreamStatus, last.UpstreamRequestID = response.StatusCode, upstreamRequestID(response.Header)
}

func (t *requestTrace) attemptOutcome(result completion) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.attempts) == 0 {
		return
	}
	last := &t.attempts[len(t.attempts)-1]
	last.FinishReason, last.IncompleteReason = boundedDiagnostic(result.Finish), boundedDiagnostic(result.IncompleteReason)
	t.log.FinishReason, t.log.IncompleteReason = last.FinishReason, last.IncompleteReason
}

func (t *requestTrace) attemptMetrics(log RequestLog, first time.Time, diagnostic upstreamDiagnostic) {
	t.mu.Lock()
	defer t.mu.Unlock()
	last := &t.attempts[len(t.attempts)-1]
	last.UpstreamErrorKind, last.UpstreamErrorCode = diagnostic.Kind, diagnostic.Code
	if !first.IsZero() {
		last.FirstTokenMS = intPointer(max(0, first.Sub(last.StartedAt).Milliseconds()))
	}
	if log.UsageRecorded && log.UsageWarning == "" {
		last.InputTokens, last.OutputTokens = log.InputTokens, log.OutputTokens
		if log.CacheReadRecorded && log.CacheReadTokens <= log.InputTokens {
			last.CacheReadTokens = intPointer(log.CacheReadTokens)
		}
	}
	if log.CostStatus == "estimated" {
		last.CostMicros = intPointer(log.CostMicros)
		last.CNYMicros = cnyCost(log.CostMicros, last.CNYRate)
	}
}

func (t *requestTrace) usage(result completion) {
	t.mu.Lock()
	result.recordLogUsage(&t.log)
	t.mu.Unlock()
}

func (t *requestTrace) appendResponse(data []byte) {
	if len(data) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.log.FirstByteMS == nil {
		ms := time.Since(t.log.CreatedAt).Milliseconds()
		t.log.FirstByteMS = &ms
	}
	if t.log.Stream {
		t.log.State = "streaming"
	}
	remaining := requestBodyLimit - len(t.response)
	if len(data) > remaining {
		t.responseTruncated = true
		data = data[:remaining]
	}
	t.response = append(t.response, data...)
}

func (t *requestTrace) summary() RequestLog {
	t.mu.Lock()
	defer t.mu.Unlock()
	log := t.log
	if activeRequest(log.State) {
		log.DurationMS = time.Since(log.CreatedAt).Milliseconds()
		if log.FirstContentMS != nil {
			log.GenerationMS = intPointer(max(log.DurationMS-*log.FirstContentMS, 0))
		}
	}
	return log
}

func (t *requestTrace) payload() requestPayload {
	t.mu.Lock()
	payload := requestPayload{Available: true, RequestBody: t.requestBody, RequestTruncated: t.requestTruncated, ResponseTruncated: t.responseTruncated, Attempts: append([]requestAttempt{}, t.attempts...)}
	raw, stream := string(t.response), t.log.Stream
	t.mu.Unlock()
	payload.ResponseBody = safeResponseBody(raw, stream)
	if len(payload.ResponseBody) > requestBodyLimit {
		payload.ResponseBody = strings.ToValidUTF8(payload.ResponseBody[:requestBodyLimit], "")
		payload.ResponseTruncated = true
	}
	return payload
}

func (a *App) finishRequestTrace(t *requestTrace, log *RequestLog) error {
	return a.finishRequestTraceWithOptions(t, log, nil)
}

func (a *App) finishRequestTraceWithOptions(t *requestTrace, log *RequestLog, options *RuntimeOptions) error {
	now := time.Now()
	if log.RequestID == "" {
		log.RequestID = "req_" + randomToken()[:20]
	}
	log.DurationMS, log.FinishedAt = now.Sub(log.CreatedAt).Milliseconds(), &now
	log.State = "completed"
	if log.Status >= 400 {
		log.State = "failed"
	}
	if log.Status == 499 {
		log.State = "cancelled"
	}
	t.endAttempt(log.Status, log.Error)
	payload := t.payload()
	finalAttempt := *log
	sumAttemptCosts(log, payload.Attempts)
	t.mu.Lock()
	log.FirstByteMS = t.log.FirstByteMS
	t.log = *log
	t.mu.Unlock()
	if options == nil {
		current := a.runtimeOptions()
		options = &current
	}
	err := a.commitCoreAccounting(context.Background(), log, payload.Attempts)
	if err != nil {
		if queueErr := a.enqueueAccountingRetry(*log, payload.Attempts); queueErr != nil {
			slog.Error("请求统计补记任务保存失败", "request_id", log.RequestID, "error", queueErr)
		}
		slog.Error("请求统计保存失败", "request_id", log.RequestID, "error", err)
		a.recordAccountingFailure(log.RequestID, "用量和预算保存失败", true)
	}
	var analysisErr, summaryErr error
	analysisAttempted := err == nil
	a.summaryMu.Lock()
	transactionErr := a.DB.Transaction(func(tx *gorm.DB) error {
		if analysisAttempted {
			analysisErr = tx.Transaction(func(analysisTx *gorm.DB) error {
				if err := recordRoutingQuality(analysisTx, log, payload); err != nil {
					return err
				}
				return recordRequestInsights(analysisTx, &finalAttempt, payload)
			})
		}
		summaryErr = tx.Transaction(func(summaryTx *gorm.DB) error {
			if err := saveRequestSummary(summaryTx, *log, &finalAttempt, payload, *options); err != nil {
				return err
			}
			if a.summaryCount+1 > int64(requestSummaryLimit(*options)) {
				return trimRequestSummaryLimit(summaryTx, options.RequestDigestLimit)
			}
			return nil
		})
		return nil
	})
	if transactionErr != nil {
		if analysisAttempted && analysisErr == nil {
			analysisErr = transactionErr
		}
		if summaryErr == nil {
			summaryErr = transactionErr
		}
	} else if summaryErr == nil {
		if a.summaryCount+1 > int64(requestSummaryLimit(*options)) {
			a.summaryCount = int64(requestSummaryLimit(*options))
		} else {
			a.summaryCount++
		}
	}
	a.summaryMu.Unlock()
	if analysisErr != nil {
		slog.Error("请求分析保存失败，用量与预算已保存", "request_id", log.RequestID, "error", analysisErr)
		a.recordAccountingFailure(log.RequestID, "请求分析保存失败", false)
	}
	if summaryErr != nil {
		slog.Error("请求摘要保存失败", "request_id", log.RequestID, "error", summaryErr)
		a.recordAccountingFailure(log.RequestID, "请求摘要保存失败", false)
	}
	a.mu.Lock()
	delete(a.activeRequests, log.ID)
	a.cacheFinishedRequest(*log, payload)
	a.mu.Unlock()
	return err
}

type accountingFailure struct {
	Count     int64     `json:"count"`
	Pending   int64     `json:"pending"`
	At        time.Time `json:"at"`
	RequestID string    `json:"request_id"`
	Message   string    `json:"message"`
}

type accountingStatus struct {
	Usage       *accountingFailure `json:"usage,omitempty"`
	Diagnostics *accountingFailure `json:"diagnostics,omitempty"`
}

func (a *App) recordAccountingFailure(requestID, message string, usage bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	last := &a.accounting.Diagnostics
	if usage {
		last = &a.accounting.Usage
	}
	failure := accountingFailure{Count: 1, At: time.Now(), RequestID: requestID, Message: message}
	if *last != nil {
		failure.Count += (*last).Count
	}
	failure.Pending = 1
	if *last != nil {
		failure.Pending += (*last).Pending
	}
	*last = &failure
}

type requestCaptureWriter struct {
	gin.ResponseWriter
	trace    *requestTrace
	ctx      context.Context
	writeErr error
}

func (w *requestCaptureWriter) Write(data []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.ResponseWriter.Write(data)
	w.writeErr = err
	w.trace.appendResponse(data[:n])
	return n, err
}

func (w *requestCaptureWriter) WriteString(data string) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.ResponseWriter.WriteString(data)
	w.writeErr = err
	w.trace.appendResponse([]byte(data[:n]))
	return n, err
}

func (w *requestCaptureWriter) FlushError() error {
	w.ResponseWriter.WriteHeaderNow()
	// Gin 的 Flush 不返回错误，展开后检查底层连接的刷新结果。
	writer := http.ResponseWriter(w.ResponseWriter)
	if wrapped, ok := writer.(interface{ Unwrap() http.ResponseWriter }); ok {
		writer = wrapped.Unwrap()
	}
	w.writeErr = http.NewResponseController(writer).Flush()
	return w.writeErr
}

func redactLogValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := object{}
		for key, value := range typed {
			switch strings.ToLower(strings.ReplaceAll(key, "-", "_")) {
			case "authorization", "x_api_key", "x_goog_api_key", "api_key", "access_token", "refresh_token", "password", "secret", "client_secret":
				result[key] = "[已隐藏]"
			case "inlinedata", "inline_data":
				data := obj(redactLogValue(value))
				if _, exists := data["data"]; exists {
					data["data"] = "[已省略 base64 数据]"
				}
				result[key] = data
			default:
				result[key] = redactLogValue(value)
			}
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for i, value := range typed {
			result[i] = redactLogValue(value)
		}
		return result
	case string:
		if strings.HasPrefix(typed, "data:") && strings.Contains(typed, ";base64,") {
			return "[已省略 base64 数据]"
		}
	}
	return value
}

func boundedLogJSON(value any) (string, bool) {
	raw, err := json.MarshalIndent(redactLogValue(value), "", "  ")
	if err != nil {
		return "[内容无法记录]", false
	}
	truncated := len(raw) > requestBodyLimit
	if truncated {
		raw = raw[:requestBodyLimit]
	}
	return strings.ToValidUTF8(string(raw), ""), truncated
}

func safeResponseBody(raw string, stream bool) string {
	if raw == "" {
		return ""
	}
	if !stream {
		value, err := decodeJSON([]byte(raw))
		if err != nil {
			return "[响应内容未完整记录，无法显示 JSON 原文]"
		}
		text, _ := boundedLogJSON(value)
		return text
	}
	var result strings.Builder
	scanner := bufio.NewScanner(strings.NewReader(raw))
	scanner.Buffer(make([]byte, 4096), requestBodyLimit+1)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			result.WriteString("data: [DONE]\n\n")
			continue
		}
		value, err := decodeJSON([]byte(data))
		if err != nil {
			continue
		}
		result.WriteString("data: " + jsonString(redactLogValue(value)) + "\n\n")
	}
	return result.String()
}
