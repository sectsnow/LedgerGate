package app

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
)

type usageDetails struct {
	CacheReadSeen   bool
	CacheWriteSeen  bool
	cacheWriteTotal *int64
	cacheWrite5m    *int64
	ReasoningTokens *int64
	UsageWarning    string
}

func (result *completion) recordUsageDetails(usage object, protocol string) (*int64, *int64) {
	read := func(source object, field string) *int64 {
		value, exists := source[field]
		if !exists {
			return nil
		}
		count, ok := number(value)
		if !ok || math.IsNaN(count) || math.IsInf(count, 0) || count < 0 || count > 1_000_000_000_000_000 || math.Trunc(count) != count {
			result.UsageWarning = "上游 Token 用量无效，无法核算费用"
			return nil
		}
		return intPointer(int64(count))
	}
	input, output, details := "input_tokens", "output_tokens", "input_tokens_details"
	if protocol == "openai" {
		input, output, details = "prompt_tokens", "completion_tokens", "prompt_tokens_details"
	}
	cache := obj(usage[details])
	if protocol == "anthropic" {
		cache = usage
	}
	hit := read(cache, "cached_tokens")
	if hit == nil {
		hit = read(cache, "cache_read_input_tokens")
	}
	if hit == nil {
		hit = read(usage, "prompt_cache_hit_tokens")
	}
	if hit != nil {
		result.CacheRead, result.CacheReadSeen = *hit, true
	}

	// 总写入与不同有效期的分项可以跨帧到达，缺失字段沿用上次有效值。
	total := read(cache, "cache_creation_input_tokens")
	if total == nil {
		total = read(cache, "cache_creation_tokens")
	}
	creation := obj(usage["cache_creation"])
	five := read(creation, "ephemeral_5m_input_tokens")
	one := read(creation, "ephemeral_1h_input_tokens")
	if one == nil {
		one = read(cache, "cache_creation_1h_tokens")
	}
	if total != nil {
		result.cacheWriteTotal = total
		if *total == 0 {
			result.cacheWrite5m, result.CacheWrite1h = nil, 0
		}
	}
	if five != nil {
		result.cacheWrite5m = five
	}
	if one != nil {
		result.CacheWrite1h = *one
	}
	if total != nil || five != nil || one != nil {
		result.CacheWriteSeen = true
		result.CacheWrite = result.CacheWrite1h
		if result.cacheWrite5m != nil {
			result.CacheWrite += *result.cacheWrite5m
		}
		if result.cacheWriteTotal != nil {
			result.CacheWrite = max(*result.cacheWriteTotal, result.CacheWrite)
		}
	}
	outputDetails := "output_tokens_details"
	if protocol == "openai" {
		outputDetails = "completion_tokens_details"
	}
	if value := read(obj(usage[outputDetails]), "reasoning_tokens"); value != nil {
		result.ReasoningTokens = value
	}
	return read(usage, input), read(usage, output)
}

func reasoningEffort(body object) string {
	value := str(body["reasoning_effort"])
	if value == "" {
		value = str(obj(body["reasoning"])["effort"])
	}
	if value == "" {
		value = str(obj(body["output_config"])["effort"])
	}
	if value == "" {
		thinking := obj(obj(body["generationConfig"])["thinkingConfig"])
		value = str(thinking["thinkingLevel"])
		if budget, ok := number(thinking["thinkingBudget"]); ok && budget >= -1 && budget <= 1_000_000_000 && math.Trunc(budget) == budget {
			value += " · " + strconv.FormatInt(int64(budget), 10) + " Token"
		}
	}
	if value == "" {
		thinking := obj(body["thinking"])
		value = str(thinking["type"])
		if budget, ok := number(thinking["budget_tokens"]); ok && budget >= 0 && budget <= 1_000_000_000 && math.Trunc(budget) == budget {
			value += " · " + strconv.FormatInt(int64(budget), 10) + " Token"
		}
	}
	// 只保存简短参数，避免异常请求把整段内容写入日志。
	text := []rune(strings.TrimSpace(value))
	return string(text[:min(len(text), 80)])
}

type requestTimings struct {
	Started      time.Time
	First        time.Time
	FirstContent time.Time
	Finished     time.Time
}

func (t *requestTrace) recordTimings(timing requestTimings) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !timing.First.IsZero() {
		t.log.FirstTokenMS = intPointer(timing.First.Sub(timing.Started).Milliseconds())
	}
	if !timing.FirstContent.IsZero() {
		t.log.FirstContentMS = intPointer(timing.FirstContent.Sub(timing.Started).Milliseconds())
	}
}

func (timing *requestTimings) observe(event sseEvent, protocol string, received time.Time) bool {
	value, err := decodeJSON([]byte(event.Data))
	body, ok := value.(map[string]any)
	return timing.observeInspection(event, protocol, received, inspectedSSEEvent{Value: value, ParseErr: err, HasOutput: err == nil && ok && streamEventHasOutputBody(event, protocol, body)})
}

func (timing *requestTimings) observeInspection(event sseEvent, protocol string, received time.Time, inspection inspectedSSEEvent) bool {
	if inspection.ParseErr != nil {
		return false
	}
	body, ok := inspection.Value.(map[string]any)
	if !ok {
		return false
	}
	changed := false
	if timing.First.IsZero() && streamEventStartsFirstTokenBody(event, protocol, body) {
		timing.First = received
		changed = true
	}
	if timing.FirstContent.IsZero() && inspection.HasOutput {
		timing.FirstContent = received
		changed = true
	}
	return changed
}

// Responses 首字沿用 Sub2API 默认语义口径；不据此提交响应或停止首输出保护。
func streamEventStartsFirstToken(event sseEvent, protocol string) bool {
	value, err := decodeJSON([]byte(event.Data))
	body, ok := value.(map[string]any)
	return err == nil && ok && streamEventStartsFirstTokenBody(event, protocol, body)
}

func streamEventStartsFirstTokenBody(event sseEvent, protocol string, body object) bool {
	if protocol != "responses" {
		return streamEventHasOutputBody(event, protocol, body)
	}
	switch event.kind(body) {
	case "", "response.created", "response.queued", "response.in_progress", "response.metadata", "codex.rate_limits", "codex.response.metadata", "keepalive", "ping", "error", "response.failed", "response.cancelled":
		return false
	default:
		return true
	}
}

func streamEventHasOutput(event sseEvent, protocol string) bool {
	value, err := decodeJSON([]byte(event.Data))
	if err != nil {
		return false
	}
	body, ok := value.(map[string]any)
	return ok && streamEventHasOutputBody(event, protocol, body)
}

func streamEventHasOutputBody(event sseEvent, protocol string, body object) bool {
	kind := event.kind(body)
	if protocol == "gemini" {
		return geminiHasContent(body)
	}
	if protocol == "openai" {
		for _, item := range array(body["choices"]) {
			delta := obj(obj(item)["delta"])
			for _, field := range []string{"content", "reasoning_content", "reasoning", "refusal"} {
				if str(delta[field]) != "" {
					return true
				}
			}
			for _, call := range array(delta["tool_calls"]) {
				function := obj(obj(call)["function"])
				if str(function["name"]) != "" || str(function["arguments"]) != "" {
					return true
				}
			}
		}
		return false
	}
	if protocol == "anthropic" {
		if kind == "content_block_start" {
			block := obj(body["content_block"])
			return str(block["text"]) != "" || str(block["thinking"]) != "" || str(block["type"]) == "tool_use" && str(block["name"]) != ""
		}
		if kind == "content_block_delta" {
			delta := obj(body["delta"])
			return str(delta["text"]) != "" || str(delta["thinking"]) != "" || str(delta["partial_json"]) != ""
		}
		return false
	}
	switch kind {
	case "response.output_text.delta", "response.refusal.delta", "response.reasoning_text.delta", "response.reasoning_summary_text.delta", "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		return str(body["delta"]) != ""
	case "response.output_text.done", "response.reasoning_text.done", "response.reasoning_summary_text.done":
		return str(body["text"]) != ""
	case "response.refusal.done":
		return str(body["refusal"]) != ""
	case "response.function_call_arguments.done":
		return str(body["arguments"]) != ""
	case "response.custom_tool_call_input.done":
		return str(body["input"]) != ""
	case "response.content_part.added", "response.content_part.done", "response.reasoning_summary_part.added", "response.reasoning_summary_part.done":
		part := obj(body["part"])
		return str(part["text"]) != "" || str(part["refusal"]) != ""
	case "response.output_item.added", "response.output_item.done":
		return responseItemHasContent(obj(body["item"]))
	case "response.completed", "response.incomplete", "response.done":
		for _, raw := range array(obj(body["response"])["output"]) {
			if responseItemHasContent(obj(raw)) {
				return true
			}
		}
	}
	return false
}

func responseItemHasContent(item object) bool {
	if str(item["arguments"]) != "" || str(item["input"]) != "" || str(item["type"]) == "function_call" && str(item["name"]) != "" {
		return true
	}
	for _, field := range []string{"content", "summary"} {
		for _, raw := range array(item[field]) {
			part := obj(raw)
			if str(part["text"]) != "" || str(part["refusal"]) != "" {
				return true
			}
		}
	}
	return false
}

func (timing requestTimings) apply(log *RequestLog) {
	completed := time.Now()
	log.StartedAt, log.FinishedAt = &timing.Started, &completed
	log.DurationMS = completed.Sub(timing.Started).Milliseconds()
	if !timing.First.IsZero() {
		log.FirstTokenMS = intPointer(timing.First.Sub(timing.Started).Milliseconds())
	}
	if !timing.FirstContent.IsZero() {
		log.FirstContentMS = intPointer(timing.FirstContent.Sub(timing.Started).Milliseconds())
		if !timing.Finished.IsZero() {
			log.GenerationMS = intPointer(max(timing.Finished.Sub(timing.FirstContent).Milliseconds(), 0))
		}
	}
}

type requestRate struct {
	CNYRate    *float64
	CNYStale   bool
	Multiplier *float64
	Group      string
	GroupID    string
	Stale      bool
	Linked     bool
	Currency   string
}

func (a *App) recordRequestRoute(log *RequestLog, route Route, channel Channel, protocol string) requestRate {
	log.ChannelName, log.UpstreamModel, log.UpstreamProtocol = channel.Name, route.Model, protocol
	log.AccountName = ""
	result := requestRate{Linked: channel.AccountID != nil}
	result.Multiplier = channel.CustomMultiplier
	if !result.Linked {
		return result
	}
	account := channel.Account
	if account == nil {
		account = &Account{}
		if a.DB.Select("name", "rates", "status", "warnings", "currency", "cny_rate", "cny_stale").First(account, *channel.AccountID).Error != nil {
			return result
		}
	}
	log.AccountName = account.Name
	result.Currency = account.Currency
	result.CNYRate, result.CNYStale = account.CNYRate, account.CNYStale
	result.Stale = channel.CustomMultiplier == nil && (account.Status == "error" || strings.Contains(account.Warnings, "倍率采集失败"))
	rate, exists := readRateSnapshot(account.Rates).Channels[channel.ID]
	if exists && rate.Identity == channelRateIdentity(channel) {
		result.Group = rate.Group
		result.GroupID = rate.GroupID
		if channel.CustomMultiplier == nil && rate.Multiplier != nil && !math.IsNaN(*rate.Multiplier) && !math.IsInf(*rate.Multiplier, 0) && *rate.Multiplier >= 0 {
			result.Multiplier = rate.Multiplier
		}
	}
	return result
}

type requestCostDetail struct {
	Mode                   string     `json:"mode"`
	Rates                  priceRates `json:"rates"`
	UnitPrice              *int64     `json:"unit_price,omitempty"`
	Source                 string     `json:"source"`
	SourceURL              string     `json:"source_url"`
	PriceModel             string     `json:"price_model"`
	Reference              bool       `json:"reference"`
	Note                   string     `json:"note"`
	Tier                   string     `json:"tier"`
	BaseCostMicros         int64      `json:"base_cost_micros"`
	Multiplier             *float64   `json:"multiplier"`
	MultiplierApplied      bool       `json:"multiplier_applied"`
	RatesIncludeMultiplier bool       `json:"rates_include_multiplier"`
	MultiplierStale        bool       `json:"multiplier_stale"`
	RateGroup              string     `json:"rate_group"`
	AttemptCostMicros      *int64     `json:"attempt_cost_micros,omitempty"`
}

// 流式响应可分多帧上报输入和输出，只在结算时检查完整性。
func (result *completion) checkUsageCompleteness() {
	if result.UsageSeen && (!result.InputSeen || !result.OutputSeen) && result.UsageWarning == "" {
		result.UsageWarning = "上游未返回完整的输入和输出 Token 用量"
	}
}

func (result completion) recordLogUsage(log *RequestLog) {
	log.InputTokens, log.OutputTokens = result.Input, result.Output
	log.InputRecorded, log.OutputRecorded = result.InputSeen, result.OutputSeen
	log.CacheReadTokens, log.CacheWriteTokens, log.CacheWrite1hTokens = result.CacheRead, result.CacheWrite, result.CacheWrite1h
	log.UsageRecorded, log.CacheReadRecorded, log.CacheWriteRecorded = result.UsageSeen, result.CacheReadSeen, result.CacheWriteSeen
	log.ReasoningTokens, log.UsageWarning = result.ReasoningTokens, result.UsageWarning
}

func (a *App) recordRequestCost(log *RequestLog, result completion, group Group, route Route, channel Channel, rate requestRate) {
	log.CostSource, log.CostDetail = "", nil
	if channel.CustomMultiplier != nil {
		rate.Multiplier, rate.Stale = channel.CustomMultiplier, false
	}
	result.checkUsageCompleteness()
	result.recordLogUsage(log)
	price, warning := a.requestPricing(group, route, channel)
	if price != nil && price.MultiplierIncluded && !price.hasIndependentRate() {
		if rate.Multiplier == nil || price.AppliedMultiplier == nil || *price.AppliedMultiplier != *rate.Multiplier {
			log.CostMicros, log.CostStatus, log.CostWarning = 0, "unknown", "渠道倍率已变化，请重新同步价格"
			return
		}
		if rate.GroupID != price.RateGroupID {
			log.CostMicros, log.CostStatus, log.CostWarning = 0, "unknown", "渠道所属上游分组已变化，请重新同步价格"
			return
		}
	}
	log.CostMicros, log.CostStatus, log.CostWarning = pricedCost(result, price)
	if warning != "" {
		log.CostWarning = warning
	}
	if result.UsageWarning != "" && (price == nil || price.Mode != "request") {
		log.CostMicros, log.CostStatus, log.CostWarning = 0, "unknown", result.UsageWarning
	}
	if price == nil {
		return
	}
	log.CostSource = price.Source
	if price.Stale {
		log.CostWarning = strings.Trim(log.CostWarning+"；价格采集失败，沿用上次报价", "；")
	}
	detail := &requestCostDetail{Mode: price.Mode, Rates: price.ratesFor(result.Input), UnitPrice: price.UnitPrice, Source: price.Source, SourceURL: price.SourceURL, PriceModel: price.Model, Reference: price.Reference, Note: price.Note, BaseCostMicros: log.CostMicros, Multiplier: rate.Multiplier, MultiplierStale: rate.Stale, RateGroup: rate.Group}
	if price.MultiplierIncluded {
		detail.RatesIncludeMultiplier, detail.MultiplierApplied = true, true
		detail.Multiplier = price.AppliedMultiplier
	}
	for _, tier := range price.Tiers {
		if result.Input >= tier.Min && (tier.Max == nil || result.Input < *tier.Max) {
			detail.Tier = tier.Label
			break
		}
	}
	// 已烘焙报价保留同步时倍率，公开参考价在请求时应用渠道倍率。
	if group.priceMode() != "manual" && price.Reference && !price.MultiplierIncluded && log.CostStatus == "estimated" && (rate.Linked || channel.CustomMultiplier != nil) {
		if rate.Multiplier != nil && !rate.Stale {
			log.CostMicros, log.CostStatus, warning = pricedCost(result, price, rate.Multiplier)
			detail.MultiplierApplied = true
			if warning != "" {
				log.CostWarning = warning
			}
		} else {
			message := "渠道倍率未知，暂按基础价格估算"
			if rate.Stale {
				message = "渠道倍率已过期，暂按基础价格估算"
			}
			log.CostWarning = strings.Trim(log.CostWarning+"；"+message, "；")
		}
	}
	log.CostDetail = detail
	if log.CostStatus == "estimated" {
		detail.AttemptCostMicros = intPointer(log.CostMicros)
	}
}

func roundedRequestCost(total *big.Int, divisor int64, multiplier *float64) int64 {
	amount := new(big.Rat).SetFrac(total, big.NewInt(divisor))
	if multiplier != nil {
		rate, ok := new(big.Rat).SetString(strconv.FormatFloat(*multiplier, 'f', -1, 64))
		if !ok || rate.Sign() < 0 {
			return 0
		}
		amount.Mul(amount, rate)
	}
	amount.Add(amount, big.NewRat(1, 2))
	whole := new(big.Int).Quo(amount.Num(), amount.Denom())
	if !whole.IsInt64() {
		return int64(^uint64(0) >> 1)
	}
	return whole.Int64()
}
