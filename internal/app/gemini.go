package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

func geminiPath(model string, stream bool) string {
	path := "/v1beta/models/" + url.PathEscape(strings.TrimPrefix(model, "models/"))
	if stream {
		return path + ":streamGenerateContent?alt=sse"
	}
	return path + ":generateContent"
}

func geminiRequestModel(path string) (string, bool, error) {
	model, method := "", ""
	if index := strings.LastIndex(path, ":"); index >= 0 {
		model, method = strings.TrimPrefix(path[:index], "/"), path[index+1:]
	}
	if method != "generateContent" && method != "streamGenerateContent" {
		return "", false, errors.New("仅支持 Gemini generateContent 和 streamGenerateContent")
	}
	models, err := normalizeChannelModels([]string{model})
	if err != nil {
		return "", false, err
	}
	return models[0], method == "streamGenerateContent", nil
}

type geminiCandidateState struct {
	Finish string
	Tool   bool
}

func (result *completion) captureGeminiEnd(body object) {
	if result.geminiBlocked {
		return
	}
	if reason := str(obj(body["promptFeedback"])["blockReason"]); reason != "" && reason != "BLOCK_REASON_UNSPECIFIED" {
		result.geminiBlocked = true
		result.Finish, result.IncompleteReason = "content_filter", reason
		return
	}
	if result.geminiCandidates == nil {
		result.geminiCandidates = map[int64]geminiCandidateState{}
	}
	for position, raw := range array(body["candidates"]) {
		candidate := obj(raw)
		index := int64(position)
		if candidate["index"] != nil {
			index = integer(candidate["index"])
		}
		state := result.geminiCandidates[index]
		for _, rawPart := range array(obj(candidate["content"])["parts"]) {
			if obj(rawPart)["functionCall"] != nil {
				state.Tool = true
			}
		}
		if reason := str(candidate["finishReason"]); reason != "" && reason != "FINISH_REASON_UNSPECIFIED" {
			state.Finish = reason
		}
		result.geminiCandidates[index] = state
	}
	result.Finish = ""
	for _, state := range result.geminiCandidates {
		if state.Finish == "" {
			continue
		}
		reason := state.Finish
		switch reason {
		case "STOP":
			reason = "stop"
			if state.Tool {
				reason = "tool_calls"
			}
		case "MAX_TOKENS":
			reason = "length"
		case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY", "IMAGE_PROHIBITED_CONTENT", "IMAGE_RECITATION":
			reason = "content_filter"
		}
		if result.Finish != "" && result.Finish != reason {
			result.Finish = "multiple"
		} else {
			result.Finish = reason
		}
	}
}

func (result completion) geminiComplete() bool {
	if result.geminiBlocked {
		return true
	}
	if len(result.geminiCandidates) == 0 {
		return false
	}
	for _, state := range result.geminiCandidates {
		if state.Finish == "" {
			return false
		}
	}
	return true
}

func geminiHasContent(body object) bool {
	for _, raw := range array(body["candidates"]) {
		for _, rawPart := range array(obj(obj(raw)["content"])["parts"]) {
			for name, value := range obj(rawPart) {
				if name == "thought" || name == "thoughtSignature" {
					continue
				}
				if str(value) != "" || len(obj(value)) > 0 {
					return true
				}
			}
		}
	}
	return false
}

func (result *completion) applyGeminiUsage(body object) {
	usage, ok := body["usageMetadata"].(map[string]any)
	if !ok {
		return
	}
	if result.geminiUsage == nil {
		result.geminiUsage = object{}
	}
	for _, field := range []string{"promptTokenCount", "toolUsePromptTokenCount", "candidatesTokenCount", "thoughtsTokenCount", "cachedContentTokenCount", "totalTokenCount"} {
		if value, exists := usage[field]; exists {
			count, valid := number(value)
			if !valid || math.IsNaN(count) || math.IsInf(count, 0) || count < 0 || count > 1_000_000_000_000_000 || math.Trunc(count) != count {
				result.UsageWarning = "上游 Token 用量无效，无法核算费用"
				continue
			}
			result.geminiUsage[field] = value
		}
	}
	usage = result.geminiUsage
	mapped := object{}
	if usage["promptTokenCount"] != nil {
		mapped["input_tokens"] = usageCount(usage["promptTokenCount"]) + usageCount(usage["toolUsePromptTokenCount"])
	}
	// 思考 Token 计入输出，但单凭思考数或总数无法确定候选输出。
	if usage["candidatesTokenCount"] != nil {
		mapped["output_tokens"] = usageCount(usage["candidatesTokenCount"]) + usageCount(usage["thoughtsTokenCount"])
	}
	if value, exists := usage["cachedContentTokenCount"]; exists {
		mapped["input_tokens_details"] = object{"cached_tokens": value}
	}
	if value, exists := usage["thoughtsTokenCount"]; exists {
		mapped["output_tokens_details"] = object{"reasoning_tokens": value}
	}
	result.applyUsage(object{"usage": mapped}, "responses")
	const mismatch = "上游 Token 总量与分项不一致，无法核算费用"
	if result.UsageWarning == mismatch {
		result.UsageWarning = ""
	}
	if result.UsageWarning == "" && result.InputSeen && result.OutputSeen && usage["totalTokenCount"] != nil && usageCount(usage["totalTokenCount"]) != result.Input+result.Output {
		result.UsageWarning = mismatch
	}
}

func (a *App) fetchGeminiModels(ctx context.Context, channel Channel, key string) ([]string, error) {
	models := []string{}
	pages := map[string]bool{}
	token := ""
	for range 100 {
		query := url.Values{"pageSize": {"1000"}}
		if token != "" {
			query.Set("pageToken", token)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint(channel.BaseURL, "/v1beta/models")+"?"+query.Encode(), nil)
		if err != nil {
			return nil, errors.New("模型列表地址无效")
		}
		setUpstreamAuth(req, "gemini", key)
		resp, err := a.doRequest(req, channel.UseProxy)
		if err != nil {
			return nil, fmt.Errorf("模型列表：%w", err)
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("模型列表接口返回 HTTP %d", resp.StatusCode)
		}
		if readErr != nil || len(raw) > 2<<20 {
			return nil, errors.New("模型列表响应过大或读取失败")
		}
		value, err := decodeJSON(raw)
		if err != nil {
			return nil, errors.New("模型列表 JSON 无效")
		}
		body := obj(value)
		items, ok := body["models"].([]any)
		if !ok {
			return nil, errors.New("模型列表响应缺少有效列表")
		}
		for _, raw := range items {
			model := obj(raw)
			methods := array(model["supportedGenerationMethods"])
			if len(methods) > 0 && !slices.ContainsFunc(methods, func(value any) bool {
				return str(value) == "generateContent" || str(value) == "streamGenerateContent"
			}) {
				continue
			}
			if name := strings.TrimPrefix(str(model["name"]), "models/"); name != "" {
				models = append(models, name)
			}
		}
		if len(models) > 10000 {
			return nil, errors.New("每条渠道最多保存 10000 个模型")
		}
		if value, exists := body["nextPageToken"]; exists {
			if _, ok := value.(string); !ok {
				return nil, errors.New("模型列表分页标记无效")
			}
		}
		token = str(body["nextPageToken"])
		if token == "" {
			return normalizeChannelModels(models)
		}
		if pages[token] || len(token) > 8192 {
			return nil, errors.New("模型列表分页标记无效或重复")
		}
		pages[token] = true
	}
	return nil, errors.New("模型列表超过本次查询页数限制")
}
