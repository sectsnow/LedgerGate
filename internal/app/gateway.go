package app

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/render"
	"gorm.io/gorm"
)

type candidate struct {
	Route   Route
	Channel Channel
}

func availableChannels(db *gorm.DB) (map[uint]Channel, error) {
	channels, err := loadEnabledChannels(db)
	if err != nil {
		return nil, err
	}
	byID := make(map[uint]Channel, len(channels))
	for _, channel := range channels {
		if !blockedOnBalance(channel.Account, time.Now()) {
			byID[channel.ID] = channel
		}
	}
	return byID, nil
}

func loadEnabledChannels(db *gorm.DB) ([]Channel, error) {
	channels := []Channel{}
	accountFields := db.Session(&gorm.Session{NewDB: true}).
		Select("id", "name", "rates", "status", "warnings", "currency", "cny_rate", "cny_stale", "checked_at", "interval_seconds", "block_empty", "balance")
	err := enabledChannels(db).Select("channels.id", "channels.name", "channels.account_id", "channels.upstream_key_id",
		"channels.custom_multiplier", "channels.api_key", "channels.base_url", "channels.protocol", "channels.protocols",
		"channels.use_proxy", "channels.timeout_seconds", "channels.cooldown_seconds").
		Joins("Account", accountFields).Find(&channels).Error
	return channels, err
}

func blockedOnBalance(account *Account, now time.Time) bool {
	return account != nil && account.BlockEmpty && account.CheckedAt != nil && now.Sub(*account.CheckedAt) < time.Duration(account.IntervalSeconds*2)*time.Second &&
		(account.Status == "ok" || account.Status == "low") && account.Balance != nil && *account.Balance <= 0
}

func groupCandidates(group Group, channels map[uint]Channel) []candidate {
	result := []candidate{}
	for _, route := range group.Routes {
		if group.Strategy == "manual" && route.ID != group.ActiveRouteID {
			continue
		}
		if channel, ok := channels[route.ChannelID]; ok {
			result = append(result, candidate{route, channel})
		}
	}
	return result
}

func (a *App) candidates(group Group) []candidate {
	items, _ := loadGroupCandidates(a.DB, group)
	return items
}

func loadGroupCandidates(db *gorm.DB, group Group) ([]candidate, error) {
	ids := make([]uint, 0, len(group.Routes))
	for _, route := range group.Routes {
		ids = append(ids, route.ChannelID)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	channels, err := availableChannels(db.Where("channels.id IN ?", ids))
	return groupCandidates(group, channels), err
}

func (a *App) pick(candidates []candidate, strategy string, excluded map[uint]bool) (candidate, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	eligible := []candidate{}
	for _, item := range candidates {
		state := a.health[item.Channel.ID]
		routeState := a.routeHealth[item.Route.ID]
		if excluded[item.Channel.ID] || time.Now().Before(state.Until) || state.Probing || time.Now().Before(routeState.Until) || routeState.Probing {
			continue
		}
		eligible = append(eligible, item)
	}
	if len(eligible) == 0 {
		return candidate{}, false
	}
	if strategy == "priority" || strategy == "manual" {
		sort.SliceStable(eligible, func(i, j int) bool {
			if eligible[i].Route.Priority != eligible[j].Route.Priority {
				return eligible[i].Route.Priority < eligible[j].Route.Priority
			}
			return eligible[i].Route.ID < eligible[j].Route.ID
		})
		a.reserveProbe(eligible[0].Channel.ID)
		a.reserveRouteProbe(eligible[0].Route.ID)
		return eligible[0], true
	}
	selected, total := eligible[0], 0
	for _, item := range eligible {
		a.weights[item.Route.ID] += item.Route.Weight
		total += item.Route.Weight
		if a.weights[item.Route.ID] > a.weights[selected.Route.ID] {
			selected = item
		}
	}
	a.weights[selected.Route.ID] -= total
	a.reserveProbe(selected.Channel.ID)
	a.reserveRouteProbe(selected.Route.ID)
	return selected, true
}

// 调用方已持有 mu，冷却结束时仅放行一个恢复探测。
func (a *App) reserveProbe(id uint) {
	state := a.health[id]
	if !state.Until.IsZero() {
		state.Probing = true
		a.health[id] = state
	}
}

func (a *App) releaseProbe(id uint) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state, ok := a.health[id]
	if ok {
		state.Probing = false
		a.health[id] = state
	}
}

func setUpstreamAuth(req *http.Request, protocol, key string) {
	if protocol == "gemini" {
		req.Header.Set("x-goog-api-key", key)
	} else if protocol == "anthropic" {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("User-Agent", "LedgerGate/0.1")
}

func (a *App) listModels(c *gin.Context) {
	gemini := strings.HasPrefix(c.Request.URL.Path, "/v1beta/")
	groups := []Group{}
	if a.DB.Preload("Routes").Order("name").Find(&groups).Error != nil {
		fail(c, 500, "读取模型失败")
		return
	}
	models := []any{}
	allowed, _ := c.Get("allowed_models")
	allowedModels, _ := allowed.([]string)
	channels, err := availableChannels(a.DB.WithContext(c.Request.Context()))
	if err != nil {
		fail(c, 500, "读取可用渠道失败")
		return
	}
	for _, group := range groups {
		if len(allowedModels) > 0 && !slices.Contains(allowedModels, group.Name) {
			continue
		}
		candidates := groupCandidates(group, channels)
		if gemini {
			candidates, _ = compatibleCandidates(candidates, object{}, "gemini", map[string]preparedProtocol{})
		}
		if len(candidates) == 0 {
			continue
		}
		if gemini {
			models = append(models, object{"name": "models/" + group.Name, "displayName": group.Name, "supportedGenerationMethods": []string{"generateContent", "streamGenerateContent"}})
		} else {
			models = append(models, object{"id": group.Name, "object": "model", "created": 0, "owned_by": "ledgergate"})
		}
	}
	if gemini {
		c.JSON(200, object{"models": models})
		return
	}
	c.JSON(200, object{"object": "list", "data": models})
}

func estimateCost(input, output, inputPrice, outputPrice int64) int64 {
	if input < 0 || output < 0 || inputPrice < 0 || outputPrice < 0 {
		return 0
	}
	left := new(big.Int).Mul(big.NewInt(input), big.NewInt(inputPrice))
	right := new(big.Int).Mul(big.NewInt(output), big.NewInt(outputPrice))
	left.Add(left, right).Add(left, big.NewInt(500000)).Div(left, big.NewInt(1000000))
	if !left.IsInt64() {
		return int64(^uint64(0) >> 1)
	}
	return left.Int64()
}

func (a *App) forward(c *gin.Context, protocol string) {
	started := time.Now()
	options := a.runtimeOptions()
	requestCtx, stopRequest := context.WithTimeout(c.Request.Context(), time.Duration(options.RequestTimeoutSeconds)*time.Second)
	defer stopRequest()
	timings := requestTimings{Started: started}
	requestID := "req_" + randomToken()[:20]
	c.Header("X-Request-ID", requestID)
	log := RequestLog{RequestID: requestID, KeyID: c.GetUint("key_id"), KeyName: c.GetString("key_name"), Protocol: protocol, Status: 502, CreatedAt: started, StartedAt: &started, MetricsVersion: 3, CostStatus: "unknown"}
	log.ClientIP = requestClientIP(c)
	trace := a.beginRequestTrace(&log)
	c.Set("request_trace", trace)
	responseWriter := &requestCaptureWriter{ResponseWriter: c.Writer, trace: trace, ctx: c.Request.Context()}
	c.Writer = responseWriter
	var successGroup Group
	var successItem candidate
	var channelRecovered bool
	defer func() {
		log.RetryAt = nil
		timings.apply(&log)
		a.finishRequestTraceWithOptions(trace, &log, &options)
		if successGroup.ID != 0 {
			a.noteGatewaySuccess(successGroup, successItem, channelRecovered)
		}
	}()
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		log.Status, log.Error = 413, "请求体读取失败或超过 32 MiB"
		fail(c, log.Status, log.Error)
		return
	}
	value, err := decodeJSON(raw)
	if err != nil {
		log.Status, log.Error = 400, "请求体必须为合法 JSON"
		fail(c, log.Status, log.Error)
		return
	}
	body, ok := value.(map[string]any)
	if ok && protocol == "gemini" {
		model, stream, pathErr := geminiRequestModel(c.Param("model"))
		if pathErr != nil {
			log.Status, log.Error = 400, pathErr.Error()
			fail(c, log.Status, log.Error)
			return
		}
		body["model"], body["stream"] = model, stream
	}
	if !ok || str(body["model"]) == "" {
		log.Status, log.Error = 400, "请指定 model"
		fail(c, log.Status, log.Error)
		return
	}
	if stream, exists := body["stream"]; exists {
		if _, ok := stream.(bool); !ok {
			log.Status, log.Error = 400, "stream 必须为布尔值"
			fail(c, log.Status, log.Error)
			return
		}
	}
	log.Model, _ = body["model"].(string)
	if value, ok := c.Get("allowed_models"); ok {
		if allowed, _ := value.([]string); len(allowed) > 0 && !slices.Contains(allowed, log.Model) {
			log.Status, log.Error = 403, "此密钥不允许使用该模型"
			fail(c, 403, log.Error)
			return
		}
	}
	log.Stream, _ = body["stream"].(bool)
	log.ReasoningEffort = reasoningEffort(body)
	trace.setRequest(log, body)
	var stateInput responsesRouteInput
	var stateOwner *responsesRouteOwner
	statefulResponses := protocol == "responses" && (body["previous_response_id"] != nil || body["conversation"] != nil)
	if statefulResponses {
		stateInput = responseRouteInput(body)
		if (body["previous_response_id"] != nil && stateInput.PreviousID == "") || (body["conversation"] != nil && stateInput.ConversationID == "") {
			log.Status, log.Error = 400, "Responses previous_response_id 或 conversation 无效"
			fail(c, log.Status, log.Error)
			return
		}
	}
	var group Group
	db := a.DB.WithContext(requestCtx)
	if group, err = a.gatewayGroupByName(db, log.Model); err != nil {
		log.Status, log.Error = 503, "读取模型路由失败"
		if errors.Is(err, gorm.ErrRecordNotFound) {
			log.Status, log.Error = 404, "模型路由不存在"
		}
		fail(c, log.Status, log.Error)
		return
	}
	if statefulResponses {
		stateOwner, err = lookupResponsesRoute(db, log.KeyID, group.Name, stateInput, time.Now())
		if err != nil {
			log.Status, log.Error = 409, err.Error()
			if !errors.Is(err, errResponsesRouteUnknown) && !errors.Is(err, errResponsesRouteChanged) {
				log.Status, log.Error = 503, "读取 Responses 会话归属失败"
			}
			fail(c, log.Status, log.Error)
			return
		}
	}
	pickMember, recordSuccess := a.pickGroup, a.recordMemberSuccess
	if stateOwner != nil {
		pickMember, recordSuccess = a.pickPinnedGroup, a.recordPinnedMemberSuccess
	}
	var candidates []candidate
	prepared := map[string]preparedProtocol{}
	reloadGroup := false
	excludedRoutes, excludedChannels := map[uint]bool{}, map[uint]bool{}
	blockedChannels := map[uint]bool{}
	memberAttempts := map[uint]int{}
	var previousRoute uint
	var retry *candidate
	retryProbe := false
	retryRevision := ""
	var releasePick func()
	defer func() {
		if releasePick != nil {
			releasePick()
		}
	}()
	// 上游暂时失败先留在当前成员重试；等待同样受整次请求时间预算约束。
	failure := func(item candidate, probe, retryable, channelFailure bool, header http.Header) {
		if requestCtx.Err() != nil {
			return
		}
		config := group.relayConfig()
		if group.Strategy == "priority" && retryable && memberAttempts[item.Route.ID] < config.MemberMaxAttempts {
			if log.Attempts < options.MaxAttempts {
				interval := time.Duration(config.MemberRetryIntervalSeconds) * time.Second
				trace.waitForRoute(&log, "等待同成员重试："+log.Error, time.Now().Add(interval))
				timer := time.NewTimer(interval)
				defer timer.Stop()
				select {
				case <-requestCtx.Done():
				case <-timer.C:
					retry, retryProbe, retryRevision = &item, probe, groupRoutingRevision(group)
				}
			}
			return
		}
		a.recordMemberFailure(group, item, channelFailure, header, log.Status, log.Error)
	}
	for {
		if releasePick != nil && retry == nil {
			releasePick()
			releasePick = nil
		}
		if c.Request.Context().Err() != nil {
			log.Status, log.Error = 499, "客户端已断开"
			return
		}
		if requestCtx.Err() != nil {
			log.Status, log.Error = 504, "请求已达到总时间上限"
			break
		}
		if log.Attempts >= options.MaxAttempts {
			if log.Error != "" {
				log.Error += "；"
			}
			log.Error += "已达到上游尝试次数上限"
			break
		}
		if reloadGroup {
			groupID := group.ID
			group = Group{}
			if group, err = a.gatewayGroupByID(db, groupID); err != nil {
				if c.Request.Context().Err() != nil {
					log.Status, log.Error = 499, "客户端已断开"
					return
				}
				if requestCtx.Err() != nil {
					log.Status, log.Error = 504, "请求已达到总时间上限"
					break
				}
				log.Status, log.Error = 503, "读取模型路由失败"
				if errors.Is(err, gorm.ErrRecordNotFound) {
					log.Status, log.Error = 404, "模型路由已不存在"
				}
				fail(c, log.Status, log.Error)
				return
			}
		}
		reloadGroup = true
		candidates, err = a.gatewayGroupCandidates(db, group)
		if err != nil {
			if requestCtx.Err() != nil {
				continue
			}
			log.Status, log.Error = 503, "读取可用渠道失败"
			break
		}
		if stateOwner != nil {
			filtered := candidates[:0]
			for _, current := range candidates {
				if current.Channel.ID == stateOwner.ChannelID && current.Route.Model == stateOwner.UpstreamModel && slices.Contains(current.Channel.supportedProtocols(), stateOwner.UpstreamProto) && responsesChannelFingerprint(current.Channel) == stateOwner.ChannelFingerprint {
					filtered = append(filtered, current)
				}
			}
			candidates = filtered
			if len(candidates) == 0 {
				log.Status, log.Error = 409, "Responses 会话原渠道或模型当前不可用，请新建会话"
				fail(c, log.Status, log.Error)
				return
			}
		}
		compatible, compatibilityError := compatibleCandidates(candidates, body, protocol, prepared)
		if len(compatible) == 0 && compatibilityError != nil {
			log.Status, log.Error = 400, "所有可选成员均无法处理本次请求："+compatibilityError.Error()
			fail(c, log.Status, log.Error)
			return
		}
		skippedIncompatible := len(candidates) - len(compatible)
		candidates = compatible
		var item candidate
		ok, probe := false, false
		if retry != nil && retryRevision == groupRoutingRevision(group) {
			for _, current := range candidates {
				if current.Route.ID == retry.Route.ID && memberAttempts[current.Route.ID] < group.relayConfig().MemberMaxAttempts && a.memberRetryAvailable(group, current, retryProbe) {
					item, ok, probe = current, true, retryProbe
					break
				}
			}
		}
		retry = nil
		if !ok {
			if releasePick != nil {
				releasePick()
				releasePick = nil
			}
			item, ok, probe = pickMember(group, candidates, excludedRoutes, excludedChannels)
		}
		if !ok {
			until, waitable := a.groupRetryAt(group, candidates, blockedChannels)
			if !waitable {
				break
			}
			trace.waitForRoute(&log, "成员暂不可用，等待冷却或恢复探测结束", until)
			// 短间隔重新筛选成员，让配置变化和其他请求的恢复结果及时生效。
			timer := time.NewTimer(min(max(time.Until(until), 0), time.Second))
			select {
			case <-requestCtx.Done():
			case <-timer.C:
			}
			timer.Stop()
			excludedRoutes, excludedChannels, memberAttempts = map[uint]bool{}, map[uint]bool{}, map[uint]int{}
			for id := range blockedChannels {
				excludedChannels[id] = true
			}
			continue
		}
		excludedRoutes[item.Route.ID] = true
		if group.Strategy != "priority" {
			excludedChannels[item.Channel.ID] = true
		}
		pickedGroup := group
		releasePick = func() {
			if probe || stateOwner == nil && pickedGroup.Strategy != "priority" {
				a.releaseProbe(item.Channel.ID)
				a.releaseRouteProbe(item.Route.ID)
				a.releaseGroupProbe(pickedGroup, item)
			}
		}
		// 前一次上游等待期间可能停用了渠道或暂停了账户，故障切换前重新核对状态。
		var current Channel
		if err := enabledChannels(db).Select("id").First(&current, item.Channel.ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				a.invalidateGatewayConfig()
				continue
			}
			if requestCtx.Err() != nil {
				continue
			}
			log.Status, log.Error = 503, "复核渠道启用状态失败"
			break
		}
		converted, upstreamProtocol, err := item.Channel.prepareRequest(body, protocol, prepared)
		if err != nil {
			log.Status, log.Error = 400, err.Error()
			if group.Strategy == "priority" {
				fail(c, log.Status, log.Error)
				return
			}
			continue
		}
		if stateOwner != nil && upstreamProtocol != stateOwner.UpstreamProto {
			log.Status, log.Error = 409, "Responses 会话原上游协议当前不可用，请新建会话"
			fail(c, log.Status, log.Error)
			return
		}

		// 每次尝试使用独立副本，保留客户端模型名供后续路由使用。
		outbound := object{}
		for key, value := range converted {
			outbound[key] = value
		}
		outbound["model"] = item.Route.Model
		path := requestPath(upstreamProtocol)
		if upstreamProtocol == "gemini" {
			path = geminiPath(item.Route.Model, log.Stream)
			delete(outbound, "model")
			delete(outbound, "stream")
		}
		if log.Stream && upstreamProtocol == "openai" {
			options := object{}
			for key, value := range obj(outbound["stream_options"]) {
				options[key] = value
			}
			options["include_usage"] = true
			outbound["stream_options"] = options
		}
		key, err := a.unseal(item.Channel.APIKey)
		if err != nil {
			log.Error = err.Error()
			if group.Strategy == "priority" {
				log.Status = 500
				fail(c, log.Status, log.Error)
				return
			}
			continue
		}
		var attemptCtx context.Context
		var cancel context.CancelFunc
		firstOutputTimeout := time.Duration(options.FirstOutputSeconds) * time.Second
		if log.Stream {
			// 流式渠道期限只约束首输出，生成阶段由空闲和整次请求预算约束。
			attemptCtx, cancel = context.WithCancel(requestCtx)
			firstOutputTimeout = min(firstOutputTimeout, time.Duration(item.Channel.TimeoutSeconds)*time.Second)
		} else {
			attemptCtx, cancel = context.WithTimeoutCause(requestCtx, time.Duration(item.Channel.TimeoutSeconds)*time.Second, errChannelResponseTimeout)
		}
		ctx, cancelCause := context.WithCancelCause(attemptCtx)
		guard := newUpstreamGuard(cancelCause, firstOutputTimeout, time.Duration(options.StreamIdleSeconds)*time.Second)
		guard.stream = log.Stream
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint(item.Channel.BaseURL, path), bytes.NewBufferString(jsonString(outbound)))
		if err != nil {
			guard.Close()
			cancel()
			log.Error = "上游请求地址无效"
			if group.Strategy == "priority" {
				log.Status = 500
				fail(c, log.Status, log.Error)
				return
			}
			continue
		}
		setUpstreamAuth(req, upstreamProtocol, key)
		copyNativeRequestHeaders(req, c.Request, protocol, upstreamProtocol)
		req.Header.Set("Content-Type", "application/json")
		if log.Stream {
			req.Header.Set("Accept", "text/event-stream")
		}
		log.ChannelID, log.Attempts = item.Channel.ID, log.Attempts+1
		memberAttempts[item.Route.ID]++
		if stateOwner != nil && !probe && memberAttempts[item.Route.ID] == 1 {
			log.RoutingReason = "使用 Responses 会话原渠道"
		} else {
			log.RoutingReason = a.groupSelectionReason(group, item, probe, memberAttempts[item.Route.ID], previousRoute, log.Error)
		}
		if skippedIncompatible > 0 {
			log.RoutingReason = fmt.Sprintf("跳过 %d 个不兼容成员；%s", skippedIncompatible, log.RoutingReason)
		}
		log.RetryAt = nil
		log.FinishReason, log.IncompleteReason = "", ""
		log.CostMicros, log.CostStatus, log.CostWarning, log.CostSource, log.CostDetail = 0, "unknown", "", "", nil
		(completion{}).recordLogUsage(&log)
		previousRoute = item.Route.ID
		rate := a.recordRequestRoute(&log, item.Route, item.Channel, upstreamProtocol)
		timings.First, timings.FirstContent, timings.Finished = time.Time{}, time.Time{}, time.Time{}
		var accountID uint
		if item.Channel.AccountID != nil {
			accountID = *item.Channel.AccountID
		}
		a.traceAttempt(trace, log, group.ID, accountID, rate, time.Now())
		resp, err := a.doRequest(req, item.Channel.UseProxy)
		if err != nil {
			cause := context.Cause(ctx)
			guard.Close()
			cancel()
			if c.Request.Context().Err() != nil {
				log.Status, log.Error = 499, "客户端已断开"
				return
			}
			log.Status, log.Error = 502, err.Error()
			if cause != nil {
				log.Error = cause.Error()
			}
			if requestCtx.Err() != nil {
				log.Status, log.Error = 504, "请求已达到总时间上限"
				trace.endAttempt(log.Status, log.Error)
				break
			}
			var connectionErr upstreamConnectionError
			connectionFailure := errors.As(err, &connectionErr)
			if cause == nil && !connectionFailure {
				log.Status = 500
				trace.endAttempt(log.Status, log.Error)
				fail(c, log.Status, log.Error)
				return
			}
			trace.endAttempt(log.Status, log.Error)
			failure(item, probe, true, connectionFailure && cause == nil, nil)
			continue
		}
		trace.attemptResponse(resp)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			result, diagnostic := readUpstreamFailure(resp.Body, upstreamProtocol, cancel)
			guard.Close()
			resp.Body.Close()
			cancel()
			log.Status, log.Error = resp.StatusCode, fmt.Sprintf("上游返回 HTTP %d", resp.StatusCode)
			if diagnostic.Kind != "" {
				log.Error += "：" + diagnostic.label()
			}
			result.checkUsageCompleteness()
			result.recordLogUsage(&log)
			if result.InputSeen && result.OutputSeen && result.UsageWarning == "" {
				a.recordRequestCost(&log, result, group, item.Route, item.Channel, rate)
			}
			trace.attemptMetrics(log, time.Time{}, diagnostic)
			if c.Request.Context().Err() != nil {
				log.Status, log.Error = 499, "客户端已断开"
				return
			}
			trace.endAttempt(log.Status, log.Error)
			if resp.StatusCode == 400 || resp.StatusCode == 422 || resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 401 && resp.StatusCode != 403 && resp.StatusCode != 404 && resp.StatusCode != 408 && resp.StatusCode != 429 {
				fail(c, log.Status, log.Error)
				return
			}
			channelFailure := resp.StatusCode == 401 || resp.StatusCode == 403
			if channelFailure {
				excludedChannels[item.Channel.ID] = true
				blockedChannels[item.Channel.ID] = true
			}
			failure(item, probe, resp.StatusCode >= 500 || resp.StatusCode == 408, channelFailure, resp.Header)
			continue
		}
		guard.attach(resp.Body)
		resp.Body = guard
		c.Set("upstream_guard", guard)
		a.mu.Lock()
		wasCooling := !a.health[item.Channel.ID].Until.IsZero() || !a.routeHealth[item.Route.ID].Until.IsZero()
		a.mu.Unlock()
		recovered := false
		if group.Strategy == "priority" {
			c.Set("upstream_committed", func() {
				recovered = recordSuccess(pickedGroup, item, probe)
				if !recovered && releasePick != nil {
					releasePick()
				}
				releasePick = nil
			})
		} else {
			c.Set("upstream_committed", nil)
		}
		var result completion
		var beforeComplete func(completion) error
		if protocol == "responses" && upstreamProtocol == "responses" {
			beforeComplete = func(result completion) error {
				if err := saveResponsesRoute(db, log.KeyID, log.Model, stateInput, result, item, upstreamProtocol, time.Now()); err != nil {
					slog.Error("保存 Responses 会话归属失败", "request_id", log.RequestID, "error", err)
					return responseProcessingError("保存 Responses 会话归属失败")
				}
				return nil
			}
		}
		if log.Stream {
			result, err = a.pipeStream(c, resp, upstreamProtocol, protocol, log.Model, obj(body["stream_options"])["include_usage"] == true, beforeComplete, &timings)
		} else {
			result, err = a.pipeResponse(c, resp, upstreamProtocol, protocol, log.Model, beforeComplete)
		}
		var diagnostic upstreamDiagnostic
		_ = errors.As(err, &diagnostic)
		var processingErr responseProcessingError
		localError := errors.As(err, &processingErr)
		if err != nil && !localError && context.Cause(ctx) != nil {
			err = context.Cause(ctx)
		}
		log.FinishReason, log.IncompleteReason = boundedDiagnostic(result.Finish), boundedDiagnostic(result.IncompleteReason)
		trace.attemptOutcome(result)
		timings.Finished = time.Now()
		resp.Body.Close()
		cancel()
		if err == nil || result.InputSeen && result.OutputSeen {
			a.recordRequestCost(&log, result, group, item.Route, item.Channel, rate)
		} else {
			result.checkUsageCompleteness()
			result.recordLogUsage(&log)
		}
		trace.attemptMetrics(log, timings.First, diagnostic)
		if err == nil {
			// 完成响应已成功写出，之后的连接关闭不再改变结果。
			log.Status, log.Error = 200, ""
			trace.endAttempt(log.Status, log.Error)
			if !log.Stream || group.Strategy != "priority" {
				recovered = recordSuccess(group, item, probe)
				if recovered {
					releasePick = nil
				}
			}
			successGroup, successItem, channelRecovered = group, item, wasCooling && recovered
			return
		}
		log.Status, log.Error = 502, err.Error()
		if c.Request.Context().Err() != nil || responseWriter.writeErr != nil {
			log.Status, log.Error = 499, "客户端已断开"
			return
		}
		if localError {
			log.Status = 500
		}
		if requestCtx.Err() != nil {
			log.Status, log.Error = 504, "请求已达到总时间上限"
		}
		trace.endAttempt(log.Status, log.Error)
		// 已出流的失败只影响本次请求，不重放，也不据此冷却成员。
		if !localError && requestCtx.Err() == nil && !c.Writer.Written() {
			failure(item, probe, true, false, nil)
		}
		if c.Writer.Written() {
			if log.Stream {
				errorType := "upstream_error"
				if localError || requestCtx.Err() != nil {
					errorType = "ledgergate_error"
				}
				body := object{"type": errorType, "message": log.Error}
				if protocol == "gemini" {
					body["code"] = log.Status
				}
				_ = writeFrame(c.Writer, "error", jsonString(object{"type": "error", "error": body}))
				c.Writer.Flush()
			}
			return
		}
		if localError {
			fail(c, log.Status, log.Error)
			return
		}
	}
	if log.Error == "" {
		log.Status, log.Error = 503, "暂无可用渠道，请检查启用状态、余额限制与冷却时间"
	}
	if log.Status < 400 || log.Status == 401 || log.Status == 403 || log.Status == 404 || log.Status == 429 {
		log.Status = 502
	}
	fail(c, log.Status, log.Error)
}

func (a *App) pipeResponse(c *gin.Context, resp *http.Response, from, to, model string, beforeComplete func(completion) error) (completion, error) {
	result := completion{}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (32<<20)+1))
	if err != nil {
		return result, errors.New("上游响应读取失败")
	}
	if len(raw) > 32<<20 {
		return result, responseProcessingError("上游响应超过 32 MiB")
	}
	value, err := decodeJSON(raw)
	if err != nil {
		return result, errors.New("上游未返回合法 JSON")
	}
	body := obj(value)
	result.applyUsage(body, from)
	if from == "responses" {
		result.ID = str(body["id"])
		result.ConversationID = responseConversationID(body["conversation"])
	}
	if body["error"] != nil {
		return result, upstreamError(body, "上游返回错误响应")
	}
	if from == to {
		if err := validateCompletion(body, from); err != nil {
			return result, err
		}
		result.captureEnd(body, from)
		if to != "gemini" {
			body["model"] = model
		}
		if beforeComplete != nil {
			if err := beforeComplete(result); err != nil {
				return result, err
			}
		}
		copyNativeResponseHeaders(c.Writer.Header(), resp.Header)
		c.Status(200)
		return result, (render.JSON{Data: body}).Render(c.Writer)
	}
	result, err = parseCompletion(body, from)
	if err != nil {
		return result, err
	}
	converted, err := completionBody(result, to, model)
	if err != nil {
		return result, err
	}
	c.Status(200)
	return result, (render.JSON{Data: converted}).Render(c.Writer)
}

func (a *App) pipeStream(c *gin.Context, resp *http.Response, from, to, model string, includeUsage bool, beforeComplete func(completion) error, metrics ...*requestTimings) (completion, error) {
	result := completion{}
	traceValue, _ := c.Get("request_trace")
	trace, _ := traceValue.(*requestTrace)
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	writer := streamWriter{writer: c.Writer, protocol: to, model: model, includeUsage: includeUsage}
	type pendingFrame struct {
		name string
		body object
	}
	var pending []pendingFrame
	pendingBytes := 0
	committed := false
	for {
		event, err := readEvent(scanner)
		received := time.Now()
		if err != nil {
			if errors.Is(err, bufio.ErrTooLong) {
				return result, responseProcessingError("单行 SSE 数据超过 4 MiB")
			}
			if errors.Is(err, io.EOF) {
				// Gemini 以正常 EOF 收尾，结束原因之后仍可能有最终用量帧。
				if from == "gemini" && result.geminiComplete() {
					return result, nil
				}
				return result, errors.New("上游流提前结束，缺少终止事件")
			}
			return result, errors.New("上游流读取失败")
		}
		inspection, err := inspectSSEEvent(event, from, &result, from != to)
		if err != nil {
			return result, err
		}
		for _, timing := range metrics {
			if timing != nil && timing.observeInspection(event, from, received, inspection) && trace != nil {
				trace.recordTimings(*timing)
			}
		}
		if trace != nil {
			trace.mu.Lock()
			if trace.log.FirstByteMS == nil {
				ms := time.Since(trace.log.CreatedAt).Milliseconds()
				trace.log.FirstByteMS = &ms
			}
			trace.mu.Unlock()
			trace.usage(result)
		}
		if from == "openai" && to == "openai" && !includeUsage {
			mapped := obj(inspection.Value)
			if len(array(mapped["choices"])) == 0 && mapped["usage"] != nil {
				pureUsage := true
				for key := range mapped {
					if key != "id" && key != "object" && key != "created" && key != "model" && key != "choices" && key != "usage" && key != "system_fingerprint" {
						pureUsage = false
						break
					}
				}
				if pureUsage {
					continue
				}
			}
			delete(mapped, "usage")
		}
		output := inspection.HasOutput
		if from == to {
			output = inspection.StartsOutput
		}
		if output || inspection.Done {
			if value, exists := c.Get("upstream_guard"); exists {
				value.(*upstreamGuard).output()
			}
		} else if !committed {
			if from != to {
				// 转换所需的 ID 和用量已提取，无须缓存不会转发的前置事件。
				continue
			}
			pendingBytes += len(event.Data) + len(event.Event)
			if pendingBytes <= 1<<20 && len(pending) < 1024 {
				pending = append(pending, pendingFrame{name: event.Event, body: obj(inspection.Value)})
				continue
			}
			// 同协议缓冲达到上限后按序透传，继续保留首输出和空闲超时保护。
		}
		if inspection.Done && beforeComplete != nil {
			if err := beforeComplete(result); err != nil {
				return result, err
			}
		}
		if !committed && from == to {
			copyNativeResponseHeaders(c.Writer.Header(), resp.Header)
		}
		committed = true
		c.Header("Content-Type", "text/event-stream; charset=utf-8")
		c.Header("Cache-Control", "no-cache")
		c.Header("X-Accel-Buffering", "no")
		if from == to {
			for _, previous := range pending {
				mapped := previous.body
				for _, target := range []object{mapped, obj(mapped["message"]), obj(mapped["response"])} {
					if _, ok := target["model"]; ok {
						target["model"] = model
					}
				}
				if err := writeFrame(c.Writer, previous.name, jsonString(mapped)); err != nil {
					return result, err
				}
			}
			pending = nil
			if event.Data != "[DONE]" {
				mapped := obj(inspection.Value)
				for _, target := range []object{mapped, obj(mapped["message"]), obj(mapped["response"])} {
					if _, ok := target["model"]; ok {
						target["model"] = model
					}
				}
				event.Data = jsonString(mapped)
			}
			if err := writeFrame(c.Writer, event.Event, event.Data); err != nil {
				return result, err
			}
			if err := http.NewResponseController(c.Writer).Flush(); err != nil {
				return result, err
			}
		} else {
			pending = nil
			if err := writer.start(result); err != nil {
				return result, err
			}
			for _, delta := range inspection.Deltas {
				if err := writer.delta(delta); err != nil {
					return result, err
				}
			}
		}
		if callback, ok := c.Get("upstream_committed"); ok && callback != nil {
			callback.(func())()
			c.Set("upstream_committed", nil)
		}
		if inspection.Done {
			if from != to {
				if err := writer.finish(&result); err != nil {
					return result, err
				}
			}
			return result, nil
		}
	}
}
