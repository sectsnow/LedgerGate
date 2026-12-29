package app

import (
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type requestRecordPoint struct {
	CNYTotals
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
	CNYTotals
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Requests            int64  `json:"requests"`
	Tokens              int64  `json:"tokens"`
	CostMicros          int64  `json:"cost_micros"`
	CostUnknownRequests int64  `json:"cost_unknown_requests"`
	CostPartialRequests int64  `json:"cost_partial_requests"`
}

func requestProtocolDistribution(db *gorm.DB, start, end time.Time, limit int) ([]requestRecordDistribution, int, error) {
	window := summaryTimeRange(db.Model(&RequestSummary{}), start, end).
		Select("id, data, metadata_version").Order("id DESC").Limit(limit)
	var groups []struct {
		Distribution requestRecordDistribution `gorm:"embedded"`
		Valid        bool
	}
	// 单独聚合损坏行以保留警告，旧行的指标只在通过 JSON 校验后读取。
	// 分半求和保留原 int64 加法的行为，避免 SQLite SUM 在极值处溢出报错。
	err := db.Raw(`WITH checked AS MATERIALIZED (
		SELECT id, CASE WHEN `+validSummaryRequest+` THEN
			CASE WHEN metadata_version >= 2 THEN 1 ELSE (`+validLegacySummaryMetadata+`) END ELSE 0 END AS valid
		FROM (?)
	), metrics AS (
		SELECT valid,
			CASE WHEN NOT valid THEN '' WHEN metadata_version >= 2 THEN protocol ELSE json_extract(data, '$.request.protocol') END AS protocol,
			CASE WHEN NOT valid THEN 0 WHEN metadata_version >= 2 THEN input_tokens ELSE COALESCE(json_extract(data, '$.request.input_tokens'), 0) END AS input_tokens,
			CASE WHEN NOT valid THEN 0 WHEN metadata_version >= 2 THEN output_tokens ELSE COALESCE(json_extract(data, '$.request.output_tokens'), 0) END AS output_tokens,
			CASE WHEN NOT valid THEN 0 WHEN metadata_version >= 2 THEN cost_micros ELSE COALESCE(json_extract(data, '$.request.cost_micros'), 0) END AS cost_micros,
			CASE WHEN valid THEN CASE WHEN json_type(data, '$.request.cny_micros') = 'integer' THEN json_extract(data, '$.request.cny_micros') END END AS cny_micros,
			CASE WHEN valid THEN json_extract(data, '$.request.cny_partial') = 1 END AS cny_partial,
			CASE WHEN NOT valid THEN '' WHEN metadata_version >= 2 THEN cost_status ELSE json_extract(data, '$.request.cost_status') END AS cost_status
		FROM checked JOIN request_summaries USING (id)
	), grouped AS (
		SELECT valid, COALESCE(NULLIF(protocol, ''), 'unknown') AS id, COUNT(*) AS requests,
			SUM(input_tokens >> 32) + SUM(output_tokens >> 32) AS token_high,
			SUM(input_tokens & 0xffffffff) + SUM(output_tokens & 0xffffffff) AS token_low,
			SUM(cny_micros >> 32) AS cny_high, SUM(cny_micros & 0xffffffff) AS cny_low,
			COUNT(cny_micros) AS cny_known, COALESCE(SUM(cny_partial),0) AS cny_partial,
			SUM(cost_micros >> 32) AS cost_high, SUM(cost_micros & 0xffffffff) AS cost_low,
			SUM(CASE WHEN cost_status = 'unknown' THEN 1 ELSE 0 END) AS cost_unknown_requests,
			SUM(CASE WHEN cost_status = 'partial' THEN 1 ELSE 0 END) AS cost_partial_requests
		FROM metrics GROUP BY valid, COALESCE(NULLIF(protocol, ''), 'unknown')
	)
	SELECT valid, id, id AS name, requests, ((token_high + (token_low >> 32)) << 32) | (token_low & 0xffffffff) AS tokens,
		COALESCE(((cny_high + (cny_low >> 32)) << 32) | (cny_low & 0xffffffff),0) AS cny_micros, cny_known, cny_partial,
		((cost_high + (cost_low >> 32)) << 32) | (cost_low & 0xffffffff) AS cost_micros, cost_unknown_requests, cost_partial_requests
	FROM grouped ORDER BY tokens DESC, requests DESC, id ASC`, window).Scan(&groups).Error
	distribution := make([]requestRecordDistribution, 0, len(groups))
	var corrupt int
	for _, row := range groups {
		if row.Valid {
			distribution = append(distribution, row.Distribution)
		} else {
			corrupt += int(row.Distribution.Requests)
		}
	}
	return distribution, corrupt, err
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
	protocolLimit := requestSummaryLimit(options)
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
	models, channels := []requestRecordDistribution{}, []requestRecordDistribution{}
	var protocols []requestRecordDistribution
	var corruptCount int
	err := a.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var setting Setting
		if err := tx.Select("request_summary_retention_days").First(&setting, 1).Error; err != nil {
			return err
		}
		from = max(from, today.AddDate(0, 0, 1-setting.RequestSummaryRetentionDays).Unix())
		protocolFrom := max(from, end.AddDate(0, 0, -protocolRetentionDays).Unix())
		bucketStart = from
		if step == 24*time.Hour {
			bucketStart = usageDay(time.Unix(from, 0)).Unix()
		}
		query := func() *gorm.DB {
			return tx.Model(&RequestHour{}).Where("hour >= ? AND hour <= ?", from, last)
		}
		if err := query().Select(`? + (hour - ?) / ? * ? AS at, SUM(requests) AS requests, SUM(errors) AS errors,
			SUM(input_tokens) AS input_tokens, SUM(output_tokens) AS output_tokens, SUM(duration_ms) AS duration_ms,
			`+cnySums+`, SUM(cost_micros) AS cost_micros, SUM(cost_unknown_requests) AS cost_unknown_requests,
			SUM(cost_partial_requests) AS cost_partial_requests`, bucketStart, bucketStart, interval, interval).
			Group("at").Order("at").Scan(&series).Error; err != nil {
			return err
		}
		const distribution = `SUM(requests) AS requests, SUM(input_tokens + output_tokens) AS tokens,
			` + cnySums + `, SUM(cost_micros) AS cost_micros, SUM(cost_unknown_requests) AS cost_unknown_requests,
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
		var err error
		protocols, corruptCount, err = requestProtocolDistribution(tx, time.Unix(protocolFrom, 0), end, protocolLimit)
		return err
	})
	if err != nil {
		fail(c, 500, "读取请求记录汇总失败")
		return
	}
	buckets := int64(0)
	if last >= from {
		buckets = (last-bucketStart)/interval + 1
	}
	result := object{"start": bucketStart, "step": interval, "buckets": buckets, "series": series, "models": models, "channels": channels, "protocols": protocols, "protocols_retention_days": protocolRetentionDays, "protocols_limit": protocolLimit}
	if dataWarning := summaryDataWarning(corruptCount); dataWarning != "" {
		result["data_warning"] = dataWarning
	}
	c.JSON(200, result)
}
