package app

import (
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type requestHistoryFilters struct {
	key         string
	model       string
	channel     string
	protocol    string
	requestType string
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
	filters := requestHistoryFilters{
		key:         strings.TrimSpace(c.Query("key")),
		model:       strings.TrimSpace(c.Query("model")),
		channel:     strings.TrimSpace(c.Query("channel")),
		protocol:    strings.TrimSpace(c.Query("protocol")),
		requestType: c.Query("request_type"),
	}
	if len(filters.key) > 160 || len(filters.model) > 160 || len(filters.channel) > 160 || len(filters.protocol) > 40 {
		fail(c, 400, "筛选内容过长")
		return requestHistoryFilters{}, false
	}
	if filters.requestType != "" && filters.requestType != "stream" && filters.requestType != "sync" {
		fail(c, 400, "请求类型无效")
		return requestHistoryFilters{}, false
	}
	return filters, true
}

func (filters requestHistoryFilters) matches(log RequestLog) bool {
	contains := func(value, query string) bool {
		return query == "" || strings.Contains(strings.ToLower(value), strings.ToLower(query))
	}
	if !contains(log.KeyName, filters.key) ||
		!contains(log.Model+"\n"+log.UpstreamModel, filters.model) ||
		!contains(log.ChannelName+"\n"+log.AccountName, filters.channel) {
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

func requestSearchMatches(log RequestLog, search string) bool {
	return search == "" || strings.Contains(strings.ToLower(strings.Join([]string{log.RequestID, log.Model, log.UpstreamModel, log.ChannelName, log.KeyName, log.ClientIP, log.Error}, "\n")), search)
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
	query := strings.TrimSpace(c.Query("q"))
	search := strings.ToLower(query)
	fullIDSearch := fullRequestID.MatchString(query)
	if len(search) > 200 {
		fail(c, 400, "搜索内容过长")
		return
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
	start, end, filterByDate, ok := requestHistoryDateRange(c)
	if !ok {
		return
	}
	all, active := a.requestSummaries()
	items := []RequestLog{}
	for _, log := range all {
		log.State = requestState(log)
		if filterByDate && !fullIDSearch && (log.CreatedAt.Before(start) || !log.CreatedAt.Before(end)) {
			continue
		}
		if state != "" && !(state == "running" && activeRequest(log.State)) && state != log.State {
			continue
		}
		if (fullIDSearch && log.RequestID != query) || !requestSearchMatches(log, search) || !filters.matches(log) {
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
	c.JSON(200, object{"items": items, "total": total, "page": page, "page_size": size, "active": active})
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
