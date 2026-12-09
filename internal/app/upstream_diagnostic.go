package app

import (
	"context"
	"io"
	"strings"
	"time"
)

type upstreamDiagnostic struct {
	Kind string
	Code string
	base string
}

func (diagnostic upstreamDiagnostic) label() string {
	return map[string]string{
		"quota": "余额或配额不足", "rate_limit": "上游限流", "model_not_found": "模型不可用",
		"authentication": "上游认证或权限失败", "context_limit": "超过模型上下文长度",
	}[diagnostic.Kind]
}

func (diagnostic upstreamDiagnostic) Error() string {
	if diagnostic.Kind == "" {
		return diagnostic.base
	}
	return diagnostic.base + "：" + diagnostic.label()
}

var upstreamErrorKinds = map[string]string{
	"insufficient_quota": "quota", "insufficient_balance": "quota", "balance_not_enough": "quota", "quota_exceeded": "quota", "billing_hard_limit_reached": "quota", "credit_balance_too_low": "quota",
	"rate_limit_exceeded": "rate_limit", "rate_limit_error": "rate_limit", "too_many_requests": "rate_limit", "resource_exhausted": "rate_limit",
	"model_not_found": "model_not_found", "model_not_available": "model_not_found", "not_found_error": "model_not_found",
	"invalid_api_key": "authentication", "api_key_invalid": "authentication", "authentication_error": "authentication", "permission_error": "authentication", "unauthenticated": "authentication", "permission_denied": "authentication",
	"context_length_exceeded": "context_limit", "context_window_exceeded": "context_limit", "prompt_too_long": "context_limit",
}

func upstreamError(body object, base string) upstreamDiagnostic {
	response := obj(body["response"])
	for _, source := range []object{obj(body["error"]), obj(response["error"]), body} {
		for _, field := range []string{"code", "type", "status"} {
			code := str(source[field])
			if len(code) > 64 {
				continue
			}
			code = strings.ToLower(code)
			if kind, ok := upstreamErrorKinds[code]; ok {
				return upstreamDiagnostic{Kind: kind, Code: code, base: base}
			}
		}
		for _, detail := range array(source["details"]) {
			if strings.EqualFold(str(obj(detail)["reason"]), "API_KEY_INVALID") {
				return upstreamDiagnostic{Kind: "authentication", Code: "api_key_invalid", base: base}
			}
		}
	}
	return upstreamDiagnostic{base: base}
}

func readUpstreamFailure(body io.Reader, protocol string, cancel context.CancelFunc) (completion, upstreamDiagnostic) {
	const limit = 16 << 10
	timer := time.AfterFunc(250*time.Millisecond, cancel)
	defer timer.Stop()
	var result completion
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil || len(raw) > limit {
		return result, upstreamDiagnostic{}
	}
	value, err := decodeJSON(raw)
	if err != nil {
		return result, upstreamDiagnostic{}
	}
	data := obj(value)
	result.applyUsage(data, protocol)
	result.applyUsage(obj(data["response"]), protocol)
	return result, upstreamError(data, "")
}
