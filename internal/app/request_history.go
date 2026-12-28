package app

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type requestHistoryFilters struct {
	search      string
	exact       bool
	key         string
	model       string
	channel     string
	protocol    string
	requestType string
}

const requestOptionLimit = 512

// 近期记录可能包含超长的未知模型名或错误文本。保留可辨认的前缀，并区分同前缀的值。
func requestOptionValue(value string) string {
	if len(value) <= requestOptionLimit {
		return value
	}
	return shortMetadata(value) + "…#" + digest(value)[:16]
}

func requestSearchValues(log RequestLog) []string {
	return []string{log.RequestID, log.Model, log.UpstreamModel, log.ChannelName, log.KeyName, log.ClientIP, log.Error}
}

type requestFilterOptions struct {
	Search      []string `json:"search"`
	Keys        []string `json:"keys"`
	Models      []string `json:"models"`
	Channels    []string `json:"channels"`
	DataWarning string   `json:"data_warning,omitempty"`
}

type requestFilterOptionSet struct {
	search   map[string]struct{}
	keys     map[string]struct{}
	models   map[string]struct{}
	channels map[string]struct{}
}

func newRequestFilterOptionSet() requestFilterOptionSet {
	return requestFilterOptionSet{
		search:   map[string]struct{}{},
		keys:     map[string]struct{}{},
		models:   map[string]struct{}{},
		channels: map[string]struct{}{},
	}
}

func (options *requestFilterOptionSet) add(log RequestLog) {
	add := func(set map[string]struct{}, values ...string) {
		for _, value := range values {
			if value != "" {
				set[requestOptionValue(value)] = struct{}{}
			}
		}
	}
	add(options.search, requestSearchValues(log)...)
	add(options.keys, log.KeyName)
	add(options.models, log.Model, log.UpstreamModel)
	add(options.channels, log.ChannelName, log.AccountName)
}

func (options requestFilterOptionSet) result() requestFilterOptions {
	values := func(items map[string]struct{}) []string {
		result := make([]string, 0, len(items))
		for item := range items {
			result = append(result, item)
		}
		sort.Strings(result)
		return result
	}
	return requestFilterOptions{Search: values(options.search), Keys: values(options.keys), Models: values(options.models), Channels: values(options.channels)}
}

func summaryDataWarning(count int) string {
	if count <= 0 {
		return ""
	}
	return fmt.Sprintf("部分历史摘要损坏，已跳过 %d 条", count)
}

func recentRequestOptions(rows []RequestLog, start, end time.Time) requestFilterOptions {
	options := newRequestFilterOptionSet()
	for _, row := range rows {
		if end.IsZero() || !row.CreatedAt.Before(start) && row.CreatedAt.Before(end) {
			options.add(row)
		}
	}
	return options.result()
}

func (a *App) requestFilterOptions(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	start, end, _, ok := requestHistoryDateRange(c)
	if !ok {
		return
	}
	switch c.Query("source") {
	case "recent":
		rows, _ := a.requestSummaries()
		c.JSON(200, recentRequestOptions(rows, start, end))
	case "history":
		options := newRequestFilterOptionSet()
		query := a.requestSummaryRange(c, start, end)
		fields := []struct {
			column string
			sets   []map[string]struct{}
		}{
			{"request_id", []map[string]struct{}{options.search}},
			{"model", []map[string]struct{}{options.search, options.models}},
			{"upstream_model", []map[string]struct{}{options.search, options.models}},
			{"channel_name", []map[string]struct{}{options.search, options.channels}},
			{"account_name", []map[string]struct{}{options.channels}},
			{"key_name", []map[string]struct{}{options.search, options.keys}},
			{"client_ip", []map[string]struct{}{options.search}},
			{"error", []map[string]struct{}{options.search}},
		}
		for _, field := range fields {
			var values []string
			if err := query.Session(&gorm.Session{}).
				Where("metadata_version <> 0 AND "+field.column+" <> ''").
				Distinct(field.column).Pluck(field.column, &values).Error; err != nil {
				fail(c, 500, "读取请求筛选选项失败")
				return
			}
			for _, value := range values {
				value = requestOptionValue(value)
				for _, set := range field.sets {
					set[value] = struct{}{}
				}
			}
		}
		corrupt, err := scanSummaryFilters(query.Where("metadata_version < 2"), options.add)
		if err != nil {
			fail(c, 500, "读取请求筛选选项失败")
			return
		}
		result := options.result()
		result.DataWarning = summaryDataWarning(corrupt)
		c.JSON(200, result)
	default:
		fail(c, 400, "请求记录来源无效")
	}
}

func requestHistoryDateRange(c *gin.Context) (time.Time, time.Time, bool, bool) {
	params := c.Request.URL.Query()
	if params.Has("range") {
		if c.Query("range") != "24h" || params.Has("start") || params.Has("end") {
			fail(c, 400, "时间范围无效")
			return time.Time{}, time.Time{}, false, false
		}
		end := time.Now()
		return end.Add(-24 * time.Hour), end, true, true
	}
	if params.Has("start") || params.Has("end") {
		start, end, ok := requestQualityRange(c)
		return start, end, true, ok
	}
	return time.Time{}, time.Time{}, false, true
}

func parseRequestHistoryFilters(c *gin.Context) (requestHistoryFilters, bool) {
	exact := c.Query("match") == "exact"
	fieldLimit, searchLimit := 160, 200
	if exact {
		fieldLimit, searchLimit = requestOptionLimit, requestOptionLimit
	}
	value := func(name string) string {
		if exact {
			return c.Query(name)
		}
		return strings.TrimSpace(c.Query(name))
	}
	filters := requestHistoryFilters{
		search:      value("q"),
		exact:       exact,
		key:         value("key"),
		model:       value("model"),
		channel:     value("channel"),
		protocol:    strings.TrimSpace(c.Query("protocol")),
		requestType: c.Query("request_type"),
	}
	if len(filters.search) > searchLimit {
		fail(c, 400, "搜索内容过长")
		return requestHistoryFilters{}, false
	}
	if len(filters.key) > fieldLimit || len(filters.model) > fieldLimit || len(filters.channel) > fieldLimit || len(filters.protocol) > 40 {
		fail(c, 400, "筛选内容过长")
		return requestHistoryFilters{}, false
	}
	if filters.requestType != "" && filters.requestType != "stream" && filters.requestType != "sync" {
		fail(c, 400, "请求类型无效")
		return requestHistoryFilters{}, false
	}
	return filters, true
}

func (filters requestHistoryFilters) match(query string, values ...string) bool {
	if query == "" {
		return true
	}
	for _, value := range values {
		if filters.exact {
			if requestOptionValue(value) == query {
				return true
			}
		} else if strings.Contains(strings.ToLower(value), strings.ToLower(query)) {
			return true
		}
	}
	return false
}

func (filters requestHistoryFilters) matches(log RequestLog) bool {
	if !filters.match(filters.key, log.KeyName) ||
		!filters.match(filters.model, log.Model, log.UpstreamModel) ||
		!filters.match(filters.channel, log.ChannelName, log.AccountName) {
		return false
	}
	if filters.protocol != "" {
		if filters.protocol == "unknown" {
			if log.Protocol != "" {
				return false
			}
		} else if !strings.EqualFold(log.Protocol, filters.protocol) {
			return false
		}
	}
	return filters.requestType == "" || filters.requestType == "stream" && log.Stream || filters.requestType == "sync" && !log.Stream
}

// 下拉选项遵守所选时段，旧接口仍可用完整编号跨日期定位。
func (filters requestHistoryFilters) globalIDSearch() bool {
	return !filters.exact && fullRequestID.MatchString(filters.search)
}

func requestClientIP(c *gin.Context) string {
	ip, err := netip.ParseAddr(c.ClientIP())
	if err != nil || ip.Zone() != "" {
		return ""
	}
	return ip.Unmap().String()
}

func (a *App) listRequests(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	page, size := 1, 0
	params := c.Request.URL.Query()
	if params.Has("page") || params.Has("page_size") {
		var err error
		page, err = strconv.Atoi(c.DefaultQuery("page", "1"))
		if err != nil || page < 1 || page > 10000000 {
			fail(c, 400, "页码无效")
			return
		}
		size, err = strconv.Atoi(c.DefaultQuery("page_size", "50"))
		if err != nil || size < 1 || size > 200 {
			fail(c, 400, "每页条数须为 1–200")
			return
		}
	}
	state := c.Query("state")
	switch state {
	case "", "running", "completed", "failed", "cancelled":
	default:
		fail(c, 400, "请求状态无效")
		return
	}
	filters, ok := parseRequestHistoryFilters(c)
	if !ok {
		return
	}
	fullIDSearch := filters.globalIDSearch()
	start, end, filterByDate, ok := requestHistoryDateRange(c)
	if !ok {
		return
	}
	filterByDate = filterByDate && !fullIDSearch
	all, active := a.requestSummaries()
	items := []RequestLog{}
	for _, log := range all {
		log.State = requestState(log)
		if filterByDate && (log.CreatedAt.Before(start) || !log.CreatedAt.Before(end)) {
			continue
		}
		if state != "" && !(state == "running" && activeRequest(log.State)) && state != log.State {
			continue
		}
		if (fullIDSearch && log.RequestID != filters.search) || !filters.match(filters.search, requestSearchValues(log)...) || !filters.matches(log) {
			continue
		}
		items = append(items, log)
	}
	total := len(items)
	if size > 0 {
		start := min((page-1)*size, total)
		items = items[start:min(start+size, total)]
	}
	if c.Request.URL.RawQuery == "" {
		c.JSON(200, items)
		return
	}
	result := object{"items": items, "total": total, "page": page, "page_size": size, "active": active}
	if c.Query("include_options") == "1" {
		result["options"] = recentRequestOptions(all, start, end)
	}
	c.JSON(200, result)
}

func (a *App) requestDetail(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	value, err := strconv.ParseUint(c.Param("id"), 10, 53)
	if err != nil || value == 0 {
		fail(c, 400, "请求编号无效")
		return
	}
	log, payload, found := a.cachedRequestDetail(uint(value))
	if !found {
		fail(c, 404, "请求已移出内存缓存或服务已重启，历史用量统计仍保留")
		return
	}
	log.State = requestState(log)
	c.JSON(200, object{"request": log, "detail": payload})
}
