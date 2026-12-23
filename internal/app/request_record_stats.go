package app

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type requestRecordPoint struct {
	At                  int64 `json:"at"`
	Requests            int64 `json:"requests"`
	Errors              int64 `json:"errors"`
	InputTokens         int64 `json:"input_tokens"`
	OutputTokens        int64 `json:"output_tokens"`
	CostMicros          int64 `json:"cost_micros"`
	CostUnknownRequests int64 `json:"cost_unknown_requests"`
	CostPartialRequests int64 `json:"cost_partial_requests"`
	DurationMS          int64 `json:"duration_ms"`
}

type requestRecordDistribution struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Requests            int64  `json:"requests"`
	Tokens              int64  `json:"tokens"`
	CostMicros          int64  `json:"cost_micros"`
	CostUnknownRequests int64  `json:"cost_unknown_requests"`
	CostPartialRequests int64  `json:"cost_partial_requests"`
}

func (a *App) requestRecordStats(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	params := c.Request.URL.Query()
	customDates := params.Has("start") || params.Has("end")
	if params.Has("range") && customDates {
		fail(c, 400, "时间范围无效")
		return
	}
	now := time.Now()
	options := a.runtimeOptions()
	protocolRetentionDays := options.digestDays()
	protocolLimit := options.RequestDigestLimit
	if protocolLimit == 0 {
		protocolLimit = 5000
	}
	step := time.Hour
	start := now.Truncate(step).Add(-23 * step)
	end := now
	today := usageDay(now)
	switch c.DefaultQuery("range", "24h") {
	case "24h":
	case "7d":
		step, start = 24*time.Hour, today.AddDate(0, 0, -6)
	case "30d":
		step, start = 24*time.Hour, today.AddDate(0, 0, -29)
	default:
		fail(c, 400, "汇总时段无效")
		return
	}
	if customDates {
		var ok bool
		start, end, ok = requestQualityRange(c)
		if !ok {
			return
		}
		step = 24 * time.Hour
	}
	switch c.Query("granularity") {
	case "":
	case "day":
		step = 24 * time.Hour
	case "hour":
		step = time.Hour
		if end.Sub(start) > 7*24*time.Hour {
			fail(c, 400, "按小时统计最多支持 7 天")
			return
		}
	default:
		fail(c, 400, "汇总粒度无效")
		return
	}
	from, interval := start.Unix(), int64(step/time.Second)
	last := end.Add(-time.Nanosecond).Truncate(time.Hour).Unix()
	bucketStart := from
	series := []requestRecordPoint{}
	models, channels, protocols := []requestRecordDistribution{}, []requestRecordDistribution{}, []requestRecordDistribution{}
	protocolFrom := from
	err := a.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var setting Setting
		if err := tx.Select("request_summary_retention_days").First(&setting, 1).Error; err != nil {
			return err
		}
		from = max(from, today.AddDate(0, 0, 1-setting.RequestSummaryRetentionDays).Unix())
		protocolFrom = max(from, end.AddDate(0, 0, -protocolRetentionDays).Unix())
		bucketStart = from
		if step == 24*time.Hour {
			bucketStart = usageDay(time.Unix(from, 0)).Unix()
		}
		query := func() *gorm.DB {
			return tx.Model(&RequestHour{}).Where("hour >= ? AND hour <= ?", from, last)
		}
		if err := query().Select(`? + (hour - ?) / ? * ? AS at, SUM(requests) AS requests, SUM(errors) AS errors,
			SUM(input_tokens) AS input_tokens, SUM(output_tokens) AS output_tokens, SUM(duration_ms) AS duration_ms,
			SUM(cost_micros) AS cost_micros, SUM(cost_unknown_requests) AS cost_unknown_requests,
			SUM(cost_partial_requests) AS cost_partial_requests`, bucketStart, bucketStart, interval, interval).
			Group("at").Order("at").Scan(&series).Error; err != nil {
			return err
		}
		const distribution = `SUM(requests) AS requests, SUM(input_tokens + output_tokens) AS tokens,
			SUM(cost_micros) AS cost_micros, SUM(cost_unknown_requests) AS cost_unknown_requests,
			SUM(cost_partial_requests) AS cost_partial_requests`
		const order = "tokens DESC, requests DESC, id"
		if err := query().Select("model AS id, COALESCE(NULLIF(model, ''), '未指定模型') AS name, " + distribution).
			Group("model").Order(order).Scan(&models).Error; err != nil {
			return err
		}
		if err := query().Select(`CAST(channel_id AS TEXT) AS id,
			COALESCE(NULLIF(MAX(channel_name), ''), CASE WHEN channel_id = 0 THEN '未选择渠道' ELSE '渠道 #' || channel_id END) AS name, ` + distribution).
			Group("channel_id").Order(order).Scan(&channels).Error; err != nil {
			return err
		}
		rows, err := tx.Model(&RequestSummary{}).Select("data").Where("created_at >= ? AND created_at < ?", time.Unix(protocolFrom, 0), end).Rows()
		if err != nil {
			return err
		}
		defer rows.Close()
		byProtocol := map[string]*requestRecordDistribution{}
		for rows.Next() {
			var data string
			if err := rows.Scan(&data); err != nil {
				return err
			}
			var value struct {
				Request RequestLog `json:"request"`
			}
			if err := json.Unmarshal([]byte(data), &value); err != nil {
				return err
			}
			id := value.Request.Protocol
			if id == "" {
				id = "unknown"
			}
			item := byProtocol[id]
			if item == nil {
				item = &requestRecordDistribution{ID: id, Name: id}
				byProtocol[id] = item
			}
			item.Requests++
			item.Tokens += value.Request.InputTokens + value.Request.OutputTokens
			item.CostMicros += value.Request.CostMicros
			if value.Request.CostStatus == "unknown" {
				item.CostUnknownRequests++
			}
			if value.Request.CostStatus == "partial" {
				item.CostPartialRequests++
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, item := range byProtocol {
			protocols = append(protocols, *item)
		}
		sort.Slice(protocols, func(i, j int) bool {
			if protocols[i].Tokens != protocols[j].Tokens {
				return protocols[i].Tokens > protocols[j].Tokens
			}
			if protocols[i].Requests != protocols[j].Requests {
				return protocols[i].Requests > protocols[j].Requests
			}
			return protocols[i].ID < protocols[j].ID
		})
		return nil
	})
	if err != nil {
		fail(c, 500, "读取请求记录汇总失败")
		return
	}
	buckets := int64(0)
	if last >= from {
		buckets = (last-bucketStart)/interval + 1
	}
	c.JSON(200, object{"start": bucketStart, "step": interval, "buckets": buckets, "series": series, "models": models, "channels": channels, "protocols": protocols, "protocols_retention_days": protocolRetentionDays, "protocols_limit": protocolLimit})
}
