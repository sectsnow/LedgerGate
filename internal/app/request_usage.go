package app

import (
	"math"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var requestDayColumns = []string{"requests", "errors", "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "cache_write1h_tokens", "cache_sample_requests", "cache_sample_input_tokens", "cache_sample_read_tokens", "cache_hit_requests", "cache_write_sample_requests", "cny_micros", "cny_known", "cny_partial", "cost_micros", "cost_unknown_requests", "cost_partial_requests", "cost_partial_micros"}
var requestHourColumns = []string{"requests", "errors", "successes", "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "cache_write1h_tokens", "cache_sample_requests", "cache_sample_input_tokens", "cache_sample_read_tokens", "cache_hit_requests", "cache_write_sample_requests", "cny_micros", "cny_known", "cny_partial", "cost_micros", "cost_unknown_requests", "cost_partial_requests", "cost_partial_micros", "duration_ms", "first_token_ms", "first_token_count", "semantic_first_token_ms", "semantic_first_token_count", "generation_ms", "generation_tokens", "last_request_unix"}

const cacheReadSampleSQL = `metrics_version > 0 AND usage_recorded AND usage_warning = '' AND input_tokens >= 0 AND cache_read_recorded AND cache_read_tokens >= 0 AND cache_read_tokens <= input_tokens`
const cacheWriteSampleSQL = `metrics_version > 0 AND usage_recorded AND usage_warning = '' AND input_tokens >= 0 AND cache_write_recorded AND cache_write_tokens >= 0 AND cache_write_tokens <= input_tokens`

func incrementSummary(tx *gorm.DB, row any, table string, keys []clause.Column, columns []string) error {
	updates := map[string]any{}
	for _, column := range columns {
		current, incoming := table+"."+column, "excluded."+column
		switch column {
		case "cost_micros", "cost_partial_micros", "cny_micros":
			updates[column] = gorm.Expr("CASE WHEN "+current+" > ? - "+incoming+" THEN ? ELSE "+current+" + "+incoming+" END", int64(math.MaxInt64), int64(math.MaxInt64))
		case "last_request_unix":
			updates[column] = gorm.Expr("MAX(COALESCE(" + current + ",0), " + incoming + ")")
		default:
			updates[column] = gorm.Expr(current + " + " + incoming)
		}
	}
	return tx.Clauses(clause.OnConflict{Columns: keys, DoUpdates: clause.Assignments(updates)}).Create(row).Error
}

func recordRequestUsage(tx *gorm.DB, log *RequestLog) error {
	day := RequestDay{Date: usageDay(log.CreatedAt).Format("2006-01-02"), Requests: 1,
		InputTokens: log.InputTokens, OutputTokens: log.OutputTokens, CacheReadTokens: log.CacheReadTokens,
		CacheWriteTokens: log.CacheWriteTokens, CacheWrite1hTokens: log.CacheWrite1hTokens, CostMicros: log.CostMicros}
	if log.MetricsVersion > 0 && log.UsageRecorded && log.UsageWarning == "" && log.InputTokens >= 0 {
		if log.CacheReadRecorded && log.CacheReadTokens >= 0 && log.CacheReadTokens <= log.InputTokens {
			day.CacheSampleRequests, day.CacheSampleInputTokens, day.CacheSampleReadTokens = 1, log.InputTokens, log.CacheReadTokens
			if log.CacheReadTokens > 0 {
				day.CacheHitRequests = 1
			}
		}
		if log.CacheWriteRecorded && log.CacheWriteTokens >= 0 && log.CacheWriteTokens <= log.InputTokens {
			day.CacheWriteSampleRequests = 1
		}
	}
	if log.Status >= 400 {
		day.Errors = 1
	}
	if log.CostStatus == "unknown" {
		day.CostMicros, day.CostUnknownRequests = 0, 1
	} else if log.CostStatus == "partial" {
		day.CostPartialRequests, day.CostPartialMicros = 1, log.CostMicros
	}
	if log.CNYMicros != nil {
		day.CNYMicros, day.CNYKnown = *log.CNYMicros, 1
		if log.CNYPartial {
			day.CNYPartial = 1
		}
	}
	if err := incrementSummary(tx, &day, "request_days", []clause.Column{{Name: "date"}}, requestDayColumns); err != nil {
		return err
	}
	hour := RequestHour{CNYTotals: day.CNYTotals, Hour: log.CreatedAt.Unix() / 3600 * 3600, ChannelID: log.ChannelID, ChannelName: log.ChannelName,
		Model: log.Model, Requests: 1, Errors: day.Errors, InputTokens: day.InputTokens, OutputTokens: day.OutputTokens,
		CacheReadTokens: day.CacheReadTokens, CacheWriteTokens: day.CacheWriteTokens, CacheWrite1hTokens: day.CacheWrite1hTokens,
		CacheSampleRequests: day.CacheSampleRequests, CacheSampleInputTokens: day.CacheSampleInputTokens, CacheSampleReadTokens: day.CacheSampleReadTokens,
		CacheHitRequests: day.CacheHitRequests, CacheWriteSampleRequests: day.CacheWriteSampleRequests,
		CostMicros: day.CostMicros, CostUnknownRequests: day.CostUnknownRequests, DurationMS: log.DurationMS}
	hour.CostPartialRequests, hour.CostPartialMicros = day.CostPartialRequests, day.CostPartialMicros
	if log.Attempts > 0 {
		hour.LastRequestUnix = log.CreatedAt.Unix()
	}
	if log.Status >= 200 && log.Status < 400 {
		hour.Successes = 1
	}
	if log.FirstTokenMS != nil {
		hour.FirstTokenMS, hour.FirstTokenCount = *log.FirstTokenMS, 1
		if log.MetricsVersion >= 2 {
			hour.SemanticFirstTokenMS, hour.SemanticFirstTokenCount = *log.FirstTokenMS, 1
		}
	}
	if log.GenerationMS != nil && *log.GenerationMS > 0 {
		hour.GenerationMS, hour.GenerationTokens = *log.GenerationMS, log.OutputTokens
	}
	return incrementSummary(tx, &hour, "request_hours", []clause.Column{{Name: "hour"}, {Name: "channel_id"}, {Name: "model"}}, requestHourColumns)
}
