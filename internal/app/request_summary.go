package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// 与内存正文分表；仅保存白名单元数据和固定分类，不落盘上游错误原文。
type RequestSummary struct {
	ID              uint      `gorm:"primaryKey;autoIncrement:false"`
	RequestID       string    `gorm:"index;size:96"`
	ClientIP        string    `gorm:"not null;default:'';size:45;index"`
	Model           string    `gorm:"index;size:160"`
	UpstreamModel   string    `gorm:"not null;default:'';size:160;index"`
	ChannelName     string    `gorm:"size:160;index"`
	AccountName     string    `gorm:"not null;default:'';size:160;index"`
	KeyName         string    `gorm:"size:160;index"`
	Protocol        string    `gorm:"not null;default:'';size:40;index:idx_request_summaries_protocol_nocase,collate:nocase"`
	InputTokens     int64     `gorm:"not null;default:0"`
	OutputTokens    int64     `gorm:"not null;default:0"`
	CostMicros      int64     `gorm:"not null;default:0"`
	CostStatus      string    `gorm:"not null;default:'';size:16"`
	Error           string    `gorm:"not null;default:'';size:160;index"`
	Stream          bool      `gorm:"not null;default:false"`
	MetadataVersion int       `gorm:"not null;default:0;index:idx_request_summaries_metadata_pending,where:metadata_version < 2"`
	State           string    `gorm:"index"`
	CreatedAt       time.Time `gorm:"index"`
	Data            string    `json:"-"`
}

func shortMetadata(s string) string {
	if len(s) > 160 {
		return strings.ToValidUTF8(s[:160], "")
	}
	return s
}
func routingClass(reason string) string {
	switch {
	case strings.Contains(reason, "探测"):
		return "恢复探测"
	case strings.Contains(reason, "重试"):
		return "成员重试"
	case strings.Contains(reason, "备用") || strings.Contains(reason, "切换"):
		return "切换可用成员"
	case strings.Contains(reason, "等待"):
		return "等待成员可用"
	default:
		return ""
	}
}
func diagnosticClass(status int) string {
	switch {
	case status == 499:
		return "客户端连接中断或取消"
	case status == 429:
		return "请求受限，请检查上游或密钥限制"
	case status == 401 || status == 403:
		return "认证或权限被拒绝"
	case status == 400 || status == 422:
		return "请求参数或能力不匹配"
	case status == 504 || status == 408:
		return "请求等待超时"
	case status >= 500:
		return "上游连接、网关处理或服务异常"
	case status >= 400:
		return "请求失败，请结合状态码排查"
	default:
		return ""
	}
}

func saveRequestSummary(tx *gorm.DB, log RequestLog, finalAttempt *RequestLog, payload requestPayload, options RuntimeOptions) error {
	var cacheSavingsMicros *int64
	if baseline, actual, ok := cacheSavings(finalAttempt); ok {
		savings := baseline - actual
		cacheSavingsMicros = &savings
	}
	log.CostDetail = nil
	log.SummaryOnly = true
	log.Error = diagnosticClass(log.Status)
	log.RoutingReason = routingClass(log.RoutingReason)
	log.RetryAt = nil
	log.AccountName = shortMetadata(log.AccountName)
	log.Model = shortMetadata(log.Model)
	log.UpstreamModel = shortMetadata(log.UpstreamModel)
	log.ChannelName = shortMetadata(log.ChannelName)
	log.KeyName = shortMetadata(log.KeyName)
	log.RequestID = shortMetadata(log.RequestID)
	log.CostWarning = ""
	log.CostSource = ""
	if log.UsageWarning != "" {
		log.UsageWarning = "上游 Token 用量不完整或无效"
	}
	log.ReasoningEffort = ""
	log.FinishReason = ""
	log.IncompleteReason = ""
	attempts := make([]requestAttempt, 0, min(len(payload.Attempts), 32))
	for _, item := range payload.Attempts[:min(len(payload.Attempts), 32)] {
		item.Error = diagnosticClass(item.Status)
		if label := (upstreamDiagnostic{Kind: item.UpstreamErrorKind}).label(); label != "" {
			item.Error = label
		}
		item.UpstreamErrorCode = ""
		item.Reason = routingClass(item.Reason)
		item.IncompleteReason = ""
		item.ChannelName = shortMetadata(item.ChannelName)
		item.AccountName = shortMetadata(item.AccountName)
		item.Model = shortMetadata(item.Model)
		item.UpstreamRequestID = shortMetadata(item.UpstreamRequestID)
		item.Protocol = shortMetadata(item.Protocol)
		item.FinishReason = ""
		attempts = append(attempts, item)
	}
	body, err := json.Marshal(gin.H{"request": log, "detail": gin.H{"available": false, "attempts": attempts}, "cache_savings_micros": cacheSavingsMicros})
	if err != nil {
		return err
	}
	row := RequestSummary{
		ID: log.ID, RequestID: log.RequestID, ClientIP: log.ClientIP, Model: log.Model, UpstreamModel: log.UpstreamModel,
		ChannelName: log.ChannelName, AccountName: log.AccountName, KeyName: log.KeyName, Protocol: log.Protocol,
		InputTokens: log.InputTokens, OutputTokens: log.OutputTokens, CostMicros: log.CostMicros, CostStatus: log.CostStatus,
		Error: log.Error, Stream: log.Stream, MetadataVersion: 2, State: log.State, CreatedAt: log.CreatedAt, Data: string(body),
	}
	if err := tx.Create(&row).Error; err != nil {
		return err
	}
	return nil
}
func trimRequestSummaries(tx *gorm.DB, now time.Time, options RuntimeOptions) error {
	days := options.RequestDigestDays
	if days == 0 {
		days = 7
	}
	cutoff := now.AddDate(0, 0, -days)
	// 先用时间索引排除所有时区下都未过期的行，再比较实际时间。
	if err := tx.Where("created_at < ? AND julianday(created_at) < julianday(?)", cutoff.UTC().Add(14*time.Hour), cutoff).Delete(&RequestSummary{}).Error; err != nil {
		return err
	}
	return trimRequestSummaryLimit(tx, options.RequestDigestLimit)
}

func trimRequestSummaryLimit(tx *gorm.DB, limit int) error {
	if limit == 0 {
		limit = 5000
	}
	return tx.Where("id IN (?)", tx.Model(&RequestSummary{}).Select("id").Order("id DESC").Offset(limit).Limit(-1)).Delete(&RequestSummary{}).Error
}

func requestSummaryLimit(options RuntimeOptions) int {
	if options.RequestDigestLimit <= 0 {
		return 5000
	}
	return options.RequestDigestLimit
}

// CASE 先排除损坏的 JSON，SQLite 可以重排 WHERE 中的 AND 条件。
const validSummaryRequest = `CASE WHEN json_valid(data) THEN json_type(data, '$.request') IS 'object' ELSE 0 END`

const validLegacySummaryMetadata = `
	COALESCE(json_type(data, '$.request.stream'), 'null') IN ('null', 'true', 'false')
	AND NOT EXISTS (SELECT 1 FROM json_each(data, '$.request')
		WHERE key IN ('request_id', 'client_ip', 'model', 'upstream_model', 'channel_name', 'account_name', 'key_name', 'protocol', 'error', 'cost_status')
			AND type NOT IN ('null', 'text'))
	AND COALESCE(json_type(data, '$.request.input_tokens'), 'null') IN ('null', 'integer')
	AND COALESCE(json_type(data, '$.request.output_tokens'), 'null') IN ('null', 'integer')
	AND COALESCE(json_type(data, '$.request.cost_micros'), 'null') IN ('null', 'integer')
	AND typeof(json_extract(data, '$.request.input_tokens')) IN ('null', 'integer')
	AND typeof(json_extract(data, '$.request.output_tokens')) IN ('null', 'integer')
	AND typeof(json_extract(data, '$.request.cost_micros')) IN ('null', 'integer')`

func migrateRequestSummaryMetadata(db *gorm.DB) error {
	var afterID uint
	for {
		var ids []uint
		if err := db.Model(&RequestSummary{}).Where("metadata_version < 2 AND id > ?", afterID).Order("id").Limit(1000).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := db.Exec(`UPDATE request_summaries SET
		request_id = COALESCE(NULLIF(request_id, ''), json_extract(data, '$.request.request_id'), ''),
		client_ip = COALESCE(NULLIF(client_ip, ''), json_extract(data, '$.request.client_ip'), ''),
		model = COALESCE(NULLIF(model, ''), json_extract(data, '$.request.model'), ''),
		upstream_model = COALESCE(NULLIF(upstream_model, ''), json_extract(data, '$.request.upstream_model'), ''),
		channel_name = COALESCE(NULLIF(channel_name, ''), json_extract(data, '$.request.channel_name'), ''),
		account_name = COALESCE(NULLIF(account_name, ''), json_extract(data, '$.request.account_name'), ''),
		key_name = COALESCE(NULLIF(key_name, ''), json_extract(data, '$.request.key_name'), ''),
		protocol = COALESCE(NULLIF(protocol, ''), json_extract(data, '$.request.protocol'), ''),
		input_tokens = COALESCE(json_extract(data, '$.request.input_tokens'), 0),
		output_tokens = COALESCE(json_extract(data, '$.request.output_tokens'), 0),
		cost_micros = COALESCE(json_extract(data, '$.request.cost_micros'), 0),
		cost_status = COALESCE(json_extract(data, '$.request.cost_status'), ''),
		error = COALESCE(NULLIF(error, ''), json_extract(data, '$.request.error'), ''),
		stream = COALESCE(json_extract(data, '$.request.stream'), 0), metadata_version = 2
		WHERE id IN ? AND metadata_version < 2 AND CASE WHEN `+validSummaryRequest+`
			THEN (`+validLegacySummaryMetadata+`) ELSE 0 END`, ids).Error; err != nil {
			return err
		}
		afterID = ids[len(ids)-1]
	}
}

// 网关与模型测试都使用 20 位 URL 安全随机串，区分大小写。
var fullRequestID = regexp.MustCompile(`^(req|test)_[A-Za-z0-9_-]{20}$`)

// SQLite 时间函数会将 23:59:59.999999999 舍入到次日。整秒边界先去掉小数，保留原时区。
const summarySecond = `datetime(substr(created_at, 1, 19) ||
	CASE WHEN substr(created_at, -6, 1) IN ('+', '-') THEN substr(created_at, -6) ELSE '' END)`

func summaryTimeRange(query *gorm.DB, start, end time.Time) *gorm.DB {
	// Timestamp offsets are limited to ±14 hours. Keep a broad indexed range before exact instant comparison.
	if !start.IsZero() {
		query = query.Where("created_at >= ?", start.UTC().Add(-14*time.Hour))
	}
	if start.Nanosecond() == 0 {
		query = query.Where(summarySecond+" >= datetime(?)", start)
	} else {
		query = query.Where("julianday(created_at) >= julianday(?)", start)
	}
	if end.IsZero() {
		return query
	}
	query = query.Where("created_at <= ?", end.UTC().Add(14*time.Hour))
	if end.Nanosecond() == 0 {
		return query.Where(summarySecond+" < datetime(?)", end)
	}
	// 截至当前时刻的查询包含刚刚写入的同一毫秒内的记录。
	return query.Where("julianday(created_at) <= julianday(?)", end)
}

func (a *App) requestSummaryRange(c *gin.Context, start, end time.Time) *gorm.DB {
	cutoff := time.Now().AddDate(0, 0, -a.runtimeOptions().digestDays())
	if start.Before(cutoff) {
		start = cutoff
	}
	return summaryTimeRange(a.DB.WithContext(c.Request.Context()).Model(&RequestSummary{}), start, end)
}

func (row RequestSummary) request() (RequestLog, error) {
	var value struct {
		Request *RequestLog `json:"request"`
	}
	if err := json.Unmarshal([]byte(row.Data), &value); err != nil {
		return RequestLog{}, err
	}
	if value.Request == nil {
		return RequestLog{}, errors.New("摘要缺少请求信息")
	}
	return *value.Request, nil
}

// 按主键翻页，先释放 SQLite 连接再解析 JSON，避免筛选时阻塞网关记账。
func scanRequestSummaries(query *gorm.DB, limit int, visit func(RequestSummary) error) error {
	var beforeID uint
	for n := 0; limit == 0 || n < limit; {
		batchSize := 128
		if limit > 0 {
			batchSize = min(batchSize, limit-n)
		}
		var batch []RequestSummary
		page := query.Session(&gorm.Session{}).Order("id DESC").Limit(batchSize)
		if beforeID != 0 {
			page = page.Where("id < ?", beforeID)
		}
		if err := page.Find(&batch).Error; err != nil {
			return err
		}
		for _, row := range batch {
			if err := visit(row); err != nil {
				return err
			}
		}
		if len(batch) < batchSize {
			return nil
		}
		n += len(batch)
		beforeID = batch[len(batch)-1].ID
	}
	return nil
}

// 仅未完成回填的旧记录需要读取 JSON，分页结果另按主键读取完整摘要。
func scanSummaryFilters(query *gorm.DB, visit func(RequestLog)) (int, error) {
	corrupt := 0
	query = query.Session(&gorm.Session{}).Select(`id, request_id, client_ip, model, upstream_model,
		channel_name, account_name, key_name, protocol, error, stream, metadata_version,
		CASE WHEN metadata_version < 2 THEN data END AS data`)
	err := scanRequestSummaries(query, 0, func(row RequestSummary) error {
		log := RequestLog{
			UpstreamModel: row.UpstreamModel, AccountName: row.AccountName,
			Protocol: row.Protocol, Error: row.Error, Stream: row.Stream,
		}
		if row.MetadataVersion < 2 {
			var err error
			log, err = row.request()
			if err != nil {
				corrupt++
				return nil
			}
		}
		log.ID = row.ID
		log.RequestID, log.ClientIP = cmp.Or(row.RequestID, log.RequestID), cmp.Or(row.ClientIP, log.ClientIP)
		log.Model, log.ChannelName, log.KeyName = cmp.Or(row.Model, log.Model), cmp.Or(row.ChannelName, log.ChannelName), cmp.Or(row.KeyName, log.KeyName)
		visit(log)
		return nil
	})
	return corrupt, err
}

// 下拉框按原值精确比较，旧接口的 Unicode 子串匹配仍由 Go 处理。
func (filters requestHistoryFilters) exactSummaryQuery(query *gorm.DB) *gorm.DB {
	if filters.search != "" {
		query = query.Where(`request_id = ? OR model = ? OR upstream_model = ? OR channel_name = ? OR key_name = ? OR client_ip = ? OR error = ?`,
			filters.search, filters.search, filters.search, filters.search, filters.search, filters.search, filters.search)
	}
	if filters.key != "" {
		query = query.Where("key_name = ?", filters.key)
	}
	if filters.model != "" {
		query = query.Where("model = ? OR upstream_model = ?", filters.model, filters.model)
	}
	if filters.channel != "" {
		query = query.Where("channel_name = ? OR account_name = ?", filters.channel, filters.channel)
	}
	if filters.protocol == "unknown" {
		query = query.Where("protocol = '' COLLATE NOCASE")
	} else if filters.protocol != "" {
		query = query.Where("protocol = ? COLLATE NOCASE", filters.protocol)
	}
	if filters.requestType != "" {
		query = query.Where("stream = ?", filters.requestType == "stream")
	}
	return query
}

func (a *App) listRequestSummaries(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 || page > 100000 {
		fail(c, 400, "页码无效")
		return
	}
	state := c.Query("state")
	if state != "" && state != "completed" && state != "failed" && state != "cancelled" {
		fail(c, 400, "摘要状态无效")
		return
	}
	filters, ok := parseRequestHistoryFilters(c)
	if !ok {
		return
	}
	start, end, _, ok := requestHistoryDateRange(c)
	if !ok {
		return
	}
	if filters.globalIDSearch() {
		start, end = time.Time{}, time.Time{}
	}
	query := a.requestSummaryRange(c, start, end)
	if state != "" {
		query = query.Where("state = ?", state)
	}
	if filters.globalIDSearch() {
		query = query.Where("request_id = ?", filters.search)
		filters.search = ""
	}
	items := []RequestLog{}
	var total int64
	var oldestID uint
	offset := (page - 1) * 50
	scanFilters := filters.search != "" || filters.key != "" || filters.model != "" || filters.channel != "" || filters.protocol != "" || filters.requestType != ""
	// 正常记录已有元数据。用部分索引识别回填失败的旧摘要，不逐条校验整张表。
	var corruptCount int
	if !scanFilters || filters.exact {
		var legacy, valid int
		if err := query.Session(&gorm.Session{}).Where("metadata_version < 2").
			Select("COUNT(*), COUNT(CASE WHEN json_valid(data) THEN 1 END)").Row().Scan(&legacy, &valid); err != nil {
			fail(c, 500, "读取请求摘要失败")
			return
		}
		scanFilters = valid > 0
		if !scanFilters {
			if legacy > 0 {
				corruptCount = legacy
				query = query.Where("metadata_version <> 0")
			}
			query = filters.exactSummaryQuery(query)
		}
	}
	if scanFilters {
		var ids []uint
		corruptCount, err = scanSummaryFilters(query, func(log RequestLog) {
			if !filters.matches(log) || !filters.match(filters.search, requestSearchValues(log)...) {
				return
			}
			if total >= int64(offset) && len(ids) < 50 {
				ids = append(ids, log.ID)
			}
			total++
			oldestID = log.ID
		})
		if err != nil {
			fail(c, 500, "读取请求摘要失败")
			return
		}
		query = query.Where("id IN ?", ids)
	} else {
		// 早发晚结的请求可能只替换后续页的旧摘要，首页和总数都不变。
		if err := query.Session(&gorm.Session{}).Select("COUNT(*), COALESCE(MIN(id), 0)").Row().Scan(&total, &oldestID); err != nil {
			fail(c, 500, "读取请求摘要失败")
			return
		}
		query = query.Offset(offset)
	}
	var rows []RequestSummary
	if int64(offset) < total && query.Select("data").Order("id DESC").Limit(50).Find(&rows).Error != nil {
		fail(c, 500, "读取请求摘要失败")
		return
	}
	for _, row := range rows {
		log, err := row.request()
		if err != nil {
			corruptCount++
			total--
			continue
		}
		items = append(items, log)
	}
	result := gin.H{"items": items, "total": total, "page": page, "page_size": 50, "active": 0, "oldest_id": oldestID}
	if warning := summaryDataWarning(corruptCount); warning != "" {
		result["data_warning"] = warning
	}
	c.JSON(200, result)
}
func (a *App) requestSummaryDetail(c *gin.Context) {
	value, err := strconv.ParseUint(c.Param("id"), 10, 53)
	if err != nil || value == 0 {
		fail(c, 400, "请求摘要编号无效")
		return
	}
	id := uint(value)
	var row RequestSummary
	err = a.requestSummaryRange(c, time.Time{}, time.Time{}).First(&row, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		fail(c, 404, "请求摘要不存在或已超过保留期限")
		return
	}
	if err != nil {
		fail(c, 500, "读取请求摘要失败")
		return
	}
	if _, err := row.request(); err != nil {
		fail(c, 500, "请求摘要损坏")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(200, "application/json; charset=utf-8", []byte(row.Data))
}

func (options RuntimeOptions) digestDays() int {
	if options.RequestDigestDays == 0 {
		return 7
	}
	return options.RequestDigestDays
}
