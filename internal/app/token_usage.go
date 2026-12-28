package app

func usageCount(value any) int64 {
	return min(max(integer(value), 0), 1_000_000_000_000_000)
}

func (result *completion) applyUsage(body object, protocol string) {
	if protocol == "gemini" {
		result.applyGeminiUsage(body)
		return
	}
	usage, exists := body["usage"].(map[string]any)
	if !exists {
		return
	}
	regular := max(result.Input-result.CacheRead-result.CacheWrite, 0)
	input, output := result.recordUsageDetails(usage, protocol)
	if input != nil {
		result.UsageSeen, result.InputSeen = true, true
		result.Input = *input
		regular = result.Input
	}
	if output != nil {
		result.UsageSeen, result.OutputSeen = true, true
		result.Output = *output
	}
	if protocol == "anthropic" {
		result.Input = regular + result.CacheRead + result.CacheWrite
	}
}

func (result completion) usageBody(protocol string) object {
	usage := object{}
	input, output, detailsField := "input_tokens", "output_tokens", "input_tokens_details"
	if protocol == "openai" {
		input, output, detailsField = "prompt_tokens", "completion_tokens", "prompt_tokens_details"
	}
	if result.InputSeen {
		usage[input] = result.Input
	}
	if result.OutputSeen {
		usage[output] = result.Output
	}
	if protocol == "anthropic" {
		if result.InputSeen {
			usage["input_tokens"] = max(result.Input-result.CacheRead-result.CacheWrite, 0)
		}
		if result.CacheReadSeen {
			usage["cache_read_input_tokens"] = result.CacheRead
		}
		if result.CacheWriteSeen {
			usage["cache_creation_input_tokens"] = result.CacheWrite
		}
		if result.CacheWrite > 0 {
			usage["cache_creation"] = object{"ephemeral_5m_input_tokens": max(result.CacheWrite-result.CacheWrite1h, 0), "ephemeral_1h_input_tokens": result.CacheWrite1h}
		}
		return usage
	}
	details := object{}
	if result.CacheReadSeen {
		details["cached_tokens"] = result.CacheRead
	}
	if result.CacheWriteSeen {
		details["cache_creation_tokens"] = result.CacheWrite
	}
	if result.CacheWrite1h > 0 {
		details["cache_creation_1h_tokens"] = result.CacheWrite1h
	}
	if len(details) > 0 {
		usage[detailsField] = details
	}
	if result.InputSeen && result.OutputSeen {
		usage["total_tokens"] = result.Input + result.Output
	}
	return usage
}
