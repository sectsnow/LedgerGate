package app

import (
	"math"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type RequestAttemptHour struct {
	CNYMicros        int64  `gorm:"not null;default:0"`
	CNYKnown         int64  `gorm:"not null;default:0"`
	Hour             int64  `gorm:"primaryKey;autoIncrement:false"`
	GroupID          uint   `gorm:"primaryKey;autoIncrement:false"`
	ChannelID        uint   `gorm:"primaryKey;autoIncrement:false"`
	UpstreamModel    string `gorm:"primaryKey"`
	AccountID        uint   `gorm:"primaryKey;autoIncrement:false"`
	Currency         string `gorm:"primaryKey"`
	ChannelName      string
	Attempts         int64
	Successes        int64
	Cancelled        int64
	FirstTokenMS     int64
	FirstTokenCount  int64
	InputTokens      int64
	OutputTokens     int64
	CacheInputTokens int64
	CacheReadTokens  int64
	KnownCosts       int64
	CostMicros       int64
}

func sumAttemptCosts(log *RequestLog, attempts []requestAttempt) {
	if len(attempts) == 0 || attempts[0].groupID == 0 {
		return
	}
	var known, converted int
	var yuan int64
	log.CNYMicros, log.CNYPartial = nil, false
	log.CostMicros = 0
	for _, attempt := range attempts {
		if attempt.CostMicros != nil {
			log.CostMicros += min(*attempt.CostMicros, math.MaxInt64-log.CostMicros)
			known++
			if attempt.CNYMicros != nil {
				yuan += min(*attempt.CNYMicros, math.MaxInt64-yuan)
				converted++
			}
		}
	}
	if converted > 0 {
		log.CNYMicros, log.CNYPartial = &yuan, converted < len(attempts)
	}
	switch {
	case known == 0:
		log.CostStatus = "unknown"
	case known < len(attempts):
		log.CostStatus = "partial"
	default:
		log.CostStatus = "estimated"
	}
}

func recordAttemptUsage(tx *gorm.DB, attempts []requestAttempt) error {
	keys := []clause.Column{{Name: "hour"}, {Name: "group_id"}, {Name: "channel_id"}, {Name: "upstream_model"}, {Name: "account_id"}, {Name: "currency"}}
	columns := []string{"attempts", "successes", "cancelled", "first_token_ms", "first_token_count", "input_tokens", "output_tokens", "cache_input_tokens", "cache_read_tokens", "known_costs", "cost_micros", "cny_micros", "cny_known"}
	for _, attempt := range attempts {
		if attempt.groupID == 0 {
			continue
		}
		row := RequestAttemptHour{
			Hour: attempt.StartedAt.Unix() / 3600 * 3600, GroupID: attempt.groupID, ChannelID: attempt.ChannelID,
			UpstreamModel: attempt.Model, AccountID: attempt.accountID, Currency: attempt.currency, ChannelName: attempt.ChannelName,
			Attempts: 1, InputTokens: attempt.InputTokens, OutputTokens: attempt.OutputTokens,
		}
		switch {
		case attempt.Status == 499:
			row.Cancelled = 1
		case attempt.Status >= 200 && attempt.Status < 300:
			row.Successes = 1
		}
		if attempt.FirstTokenMS != nil {
			row.FirstTokenMS, row.FirstTokenCount = *attempt.FirstTokenMS, 1
		}
		if attempt.CacheReadTokens != nil {
			row.CacheInputTokens, row.CacheReadTokens = attempt.InputTokens, *attempt.CacheReadTokens
		}
		if attempt.CostMicros != nil {
			row.CostMicros, row.KnownCosts = *attempt.CostMicros, 1
			if attempt.CNYMicros != nil {
				row.CNYMicros, row.CNYKnown = *attempt.CNYMicros, 1
			}
		}
		if err := incrementSummary(tx, &row, "request_attempt_hours", keys, columns); err != nil {
			return err
		}
	}
	return nil
}

type attemptQualityRow struct {
	CNYMicros           int64    `json:"cny_micros"`
	CNYKnown            int64    `json:"cny_known"`
	ChannelID           uint     `json:"channel_id"`
	Name                string   `json:"name"`
	UpstreamModel       string   `json:"upstream_model"`
	Attempts            int64    `json:"attempts"`
	Successes           int64    `json:"successes"`
	Failures            int64    `json:"failures"`
	Cancelled           int64    `json:"cancelled"`
	AverageFirstTokenMS *float64 `json:"average_first_token_ms"`
	InputTokens         int64    `json:"input_tokens"`
	OutputTokens        int64    `json:"output_tokens"`
	CacheInputTokens    int64    `json:"cache_input_tokens"`
	CacheReadTokens     int64    `json:"cache_read_tokens"`
	KnownCosts          int64    `json:"known_costs"`
	CostMicros          int64    `json:"cost_micros"`
}

func (a *App) requestAttemptQuality(c *gin.Context) {
	start, end, ok := requestQualityRange(c)
	if !ok {
		return
	}
	db := a.DB.WithContext(c.Request.Context())
	query := db.Model(&RequestAttemptHour{}).Where("hour >= ? AND hour < ?", start.Unix(), end.Unix())
	model := c.Query("model")
	if len(model) > 200 {
		fail(c, 400, "模型筛选过长")
		return
	}
	if model != "" {
		query = query.Where("group_id IN (?)", db.Model(&Group{}).Select("id").Where("name = ?", model))
	}
	upstream := "''"
	if group := c.Query("group_id"); group != "" {
		id, err := strconv.ParseUint(group, 10, 32)
		if err != nil || id == 0 {
			fail(c, 400, "模型路由编号无效")
			return
		}
		query = query.Where("group_id = ?", id).Group("upstream_model")
		upstream = "upstream_model"
	}
	rows := []attemptQualityRow{}
	if err := query.Select(`channel_id, COALESCE((SELECT name FROM channels WHERE id = channel_id), MAX(channel_name)) AS name, ` + upstream + ` AS upstream_model,
		SUM(attempts) AS attempts, SUM(successes) AS successes, SUM(cancelled) AS cancelled,
		SUM(attempts - successes - cancelled) AS failures, 1.0 * SUM(first_token_ms) / NULLIF(SUM(first_token_count), 0) AS average_first_token_ms,
		SUM(input_tokens) AS input_tokens, SUM(output_tokens) AS output_tokens,
		SUM(cache_input_tokens) AS cache_input_tokens, SUM(cache_read_tokens) AS cache_read_tokens,
		SUM(cny_micros) AS cny_micros, SUM(cny_known) AS cny_known, SUM(known_costs) AS known_costs, SUM(cost_micros) AS cost_micros`).
		Group("channel_id").Order("attempts DESC, channel_id, upstream_model").Scan(&rows).Error; err != nil {
		fail(c, 500, "读取渠道尝试统计失败")
		return
	}
	c.JSON(200, object{"items": rows})
}
