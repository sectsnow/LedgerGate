package app

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const requestAnalysisLimit = 5000

type analysisUsage struct {
	Name                string   `json:"name"`
	Known               int64    `json:"known_costs"`
	RecentKnown         int64    `json:"recent_known_costs"`
	UnknownPercent      float64  `json:"unknown_percent"`
	Change              *float64 `json:"cost_change_percent"`
	Spike               bool     `json:"spike"`
	Requests            int64    `json:"requests"`
	CostMicros          int64    `json:"cost_micros"`
	RecentCostMicros    int64    `json:"recent_cost_micros"`
	baselineCost        int64
	Unknown             int64 `json:"unknown_costs"`
	CacheReadTokens     int64 `json:"cache_read_tokens"`
	BaselineRequests    int64 `json:"-"`
	CacheSavingsMicros  int64 `json:"cache_savings_micros"`
	CacheSavingsKnown   int64 `json:"cache_savings_known"`
	CacheSavingsUnknown int64 `json:"cache_savings_unknown"`
	Retried             int64 `json:"retried_requests"`
	RetryCostMicros     int64 `json:"retry_cost_micros"`
	RetryCostKnown      int64 `json:"retry_cost_known"`
	RetryCostUnknown    int64 `json:"retry_cost_unknown"`
}

type analysisChannel struct {
	outcomes             []attemptOutcome
	ChannelID            uint      `json:"channel_id"`
	Name                 string    `json:"name"`
	Attempts             int64     `json:"attempts"`
	Failures             int64     `json:"failures"`
	RateLimits           int64     `json:"rate_limits"`
	RateLimitPercent     float64   `json:"rate_limit_percent"`
	Cancelled            int64     `json:"cancelled"`
	FirstTokens          []int64   `json:"-"`
	P95FirstTokenMS      *int64    `json:"p95_first_token_ms"`
	LongestFailureStreak int       `json:"longest_failure_streak"`
	Hours                [24]int64 `json:"hourly_attempts"`
	HourFailures         [24]int64 `json:"hourly_failures"`
}

type attemptOutcome struct {
	at     time.Time
	failed bool
}

type analysisKey struct{ kind, name string }

type analysisSample struct {
	cost, cacheRead, retryCost, retryKnown, retryUnknown int64
	known, unknown                                       bool
	savings                                              *int64
}

func (s *analysisSample) addRetry(amount *int64) {
	if amount == nil {
		s.retryUnknown++
		return
	}
	s.retryKnown++
	s.retryCost += *amount
}

func (v *analysisUsage) record(s analysisSample, recent, retried bool) {
	v.Requests++
	if s.unknown {
		v.Unknown++
	}
	if s.known {
		v.Known++
		v.CostMicros += s.cost
		if recent {
			v.RecentKnown++
			v.RecentCostMicros += s.cost
		} else {
			v.baselineCost += s.cost
			v.BaselineRequests++
		}
	}
	if s.savings != nil {
		v.CacheSavingsMicros += *s.savings
		v.CacheSavingsKnown++
	} else {
		v.CacheSavingsUnknown++
	}
	v.CacheReadTokens += s.cacheRead
	if retried {
		v.Retried++
	}
	v.RetryCostMicros += s.retryCost
	v.RetryCostKnown += s.retryKnown
	v.RetryCostUnknown += s.retryUnknown
}

func (v *analysisUsage) compare(days int, truncated bool) {
	v.UnknownPercent = percent(v.Unknown, v.Requests)
	if truncated || days < 2 || v.Unknown > 0 || v.baselineCost <= 0 || v.RecentKnown < 3 || v.BaselineRequests < 3 {
		return
	}
	ratio := float64(v.RecentCostMicros) * float64(days-1) / float64(v.baselineCost)
	change := math.Round((ratio-1)*1000) / 10
	v.Change = &change
	v.Spike = ratio >= 1.5
}

func (ch *analysisChannel) record(at requestAttempt, start time.Time, zone *time.Location) {
	if at.StartedAt.IsZero() {
		at.StartedAt = start
	}
	hour := at.StartedAt.In(zone).Hour()
	ch.Attempts++
	ch.Hours[hour]++
	if at.Status == 499 {
		ch.Cancelled++
		return
	}
	failed := at.Status < 200 || at.Status >= 300
	if failed {
		ch.Failures++
		ch.HourFailures[hour]++
	}
	if at.Status == 429 || at.UpstreamStatus == 429 {
		ch.RateLimits++
	}
	if at.FirstTokenMS != nil {
		ch.FirstTokens = append(ch.FirstTokens, *at.FirstTokenMS)
	}
	ch.outcomes = append(ch.outcomes, attemptOutcome{at.StartedAt, failed})
}

func (ch *analysisChannel) finish() {
	ch.RateLimitPercent = percent(ch.RateLimits, ch.Attempts-ch.Cancelled)
	sort.Slice(ch.FirstTokens, func(i, j int) bool { return ch.FirstTokens[i] < ch.FirstTokens[j] })
	if n := len(ch.FirstTokens); n > 0 {
		p95 := ch.FirstTokens[int(math.Ceil(float64(n)*.95))-1]
		ch.P95FirstTokenMS = &p95
	}
	// 请求并行执行时，尝试时间顺序可能不同于请求的创建或结束顺序。
	sort.SliceStable(ch.outcomes, func(i, j int) bool { return ch.outcomes[i].at.Before(ch.outcomes[j].at) })
	streak := 0
	for _, result := range ch.outcomes {
		if result.failed {
			streak++
			ch.LongestFailureStreak = max(streak, ch.LongestFailureStreak)
		} else {
			streak = 0
		}
	}
	ch.outcomes = nil
	ch.FirstTokens = nil
}

type analysisSummary struct {
	Request RequestLog     `json:"request"`
	Detail  requestPayload `json:"detail"`
	Savings *int64         `json:"cache_savings_micros"`
}

type requestAnalysisReport struct {
	Days         int                         `json:"days"`
	CoverageDays int                         `json:"coverage_days"`
	Sampled      int                         `json:"sampled_requests"`
	Truncated    bool                        `json:"truncated"`
	Source       string                      `json:"source"`
	Coverage     string                      `json:"coverage"`
	Dimensions   map[string][]*analysisUsage `json:"dimensions"`
	Channels     []*analysisChannel          `json:"channels"`
}

type analysisCollector struct {
	groups   map[analysisKey]*analysisUsage
	channels map[uint]*analysisChannel
	recent   time.Time
	zone     *time.Location
}

func (a *analysisCollector) add(row analysisSummary, created time.Time) {
	log, attempts := row.Request, row.Detail.Attempts
	total := max(len(attempts), log.Attempts)
	whole := analysisSample{cost: log.CostMicros, cacheRead: log.CacheReadTokens, savings: row.Savings,
		known: log.CostStatus == "estimated" || log.CostStatus == "partial", unknown: log.CostStatus != "estimated"}
	// 模型和 Key 按整次请求统计。跨渠道时先按尝试拆分，再合并同一请求中重复出现的渠道或账户。
	samples := map[analysisKey]*analysisSample{}
	for i, at := range attempts {
		ch := a.channels[at.ChannelID]
		if ch == nil {
			ch = &analysisChannel{ChannelID: at.ChannelID, Name: at.ChannelName}
			a.channels[at.ChannelID] = ch
		}
		ch.record(at, created, a.zone)
		last := i == total-1
		if !last {
			whole.addRetry(at.CostMicros)
		}
		account := at.AccountName
		if account == "" && last {
			account = log.AccountName
		}
		if account == "" {
			account = "未关联或未记录"
		}
		for _, key := range []analysisKey{{"channel", at.ChannelName}, {"account", account}} {
			s := samples[key]
			if s == nil {
				s = &analysisSample{}
				samples[key] = s
			}
			if at.CostMicros == nil {
				s.unknown = true
			} else {
				s.known = true
				s.cost += *at.CostMicros
			}
			if at.CacheReadTokens != nil {
				s.cacheRead += *at.CacheReadTokens
			} else if last {
				s.cacheRead += log.CacheReadTokens
			}
			if last {
				s.savings = row.Savings
			} else {
				s.addRetry(at.CostMicros)
			}
		}
	}
	if total > len(attempts) {
		whole.retryUnknown += int64(max(0, total-len(attempts)-1))
	}
	if len(attempts) == 0 && total <= 1 {
		if log.ChannelName != "" {
			samples[analysisKey{"channel", log.ChannelName}] = &whole
		}
		if log.AccountName != "" {
			samples[analysisKey{"account", log.AccountName}] = &whole
		}
	}
	samples[analysisKey{"key", log.KeyName}] = &whole
	samples[analysisKey{"model", log.Model}] = &whole
	for key, s := range samples {
		group := a.groups[key]
		if group == nil {
			group = &analysisUsage{Name: key.name}
			a.groups[key] = group
		}
		group.record(*s, !created.Before(a.recent), total > 1)
	}
}

func (a *analysisCollector) finish(report *requestAnalysisReport) {
	report.Dimensions = make(map[string][]*analysisUsage, 4)
	for key, group := range a.groups {
		group.compare(report.CoverageDays, report.Truncated)
		report.Dimensions[key.kind] = append(report.Dimensions[key.kind], group)
	}
	for key, items := range report.Dimensions {
		sort.Slice(items, func(i, j int) bool {
			if items[i].CostMicros == items[j].CostMicros {
				return items[i].Name < items[j].Name
			}
			return items[i].CostMicros > items[j].CostMicros
		})
		report.Dimensions[key] = items[:min(100, len(items))]
	}
	report.Channels = make([]*analysisChannel, 0, len(a.channels))
	for _, ch := range a.channels {
		ch.finish()
		report.Channels = append(report.Channels, ch)
	}
	items := report.Channels
	sort.Slice(items, func(i, j int) bool {
		if items[i].Attempts == items[j].Attempts {
			return items[i].ChannelID < items[j].ChannelID
		}
		return items[i].Attempts > items[j].Attempts
	})
	report.Channels = items[:min(100, len(items))]
}

func (a *App) requestAnalysis(c *gin.Context) {
	days, err := strconv.Atoi(c.DefaultQuery("days", "7"))
	model := c.Query("model")
	if err != nil || days < 1 || days > 30 || len(model) > 200 {
		fail(c, 400, "分析周期须为 1 至 30 天，模型筛选最长 200 字节")
		return
	}
	now := time.Now()
	options := a.runtimeOptions()
	report := requestAnalysisReport{Days: days, CoverageDays: min(days, options.digestDays()), Source: "request_summaries", Coverage: "仅分析保留期内最近 5000 条脱敏摘要，各维度最多展示 100 项。费用按当时价格估算，缓存节省仅统计用量和价格完整的最终尝试。"}
	cutoff := now.Add(-time.Duration(report.CoverageDays) * 24 * time.Hour)
	limit := options.RequestDigestLimit
	if limit <= 0 {
		limit = 5000
	}
	collector := analysisCollector{groups: map[analysisKey]*analysisUsage{}, channels: map[uint]*analysisChannel{}, recent: now.Add(-24 * time.Hour), zone: usageDay(now).Location()}
	db := a.DB.WithContext(c.Request.Context()).Model(&RequestSummary{}).Where("created_at >= ? AND created_at <= ?", cutoff, now)
	if model != "" {
		var retained int64
		if err := db.Session(&gorm.Session{}).Count(&retained).Error; err != nil {
			fail(c, 500, "读取摘要覆盖范围失败")
			return
		}
		report.Truncated = retained >= int64(limit)
		db = db.Where("model = ?", model)
	}
	// 分批读取并释放数据库连接，避免一次载入数千份带重试历史的 JSON。
	var beforeID uint
	for report.Sampled < requestAnalysisLimit {
		var batch []RequestSummary
		n := min(128, requestAnalysisLimit-report.Sampled)
		query := db.Session(&gorm.Session{}).Select("id", "created_at", "data")
		if beforeID != 0 {
			query = query.Where("id < ?", beforeID)
		}
		if err := query.Order("id DESC").Limit(n).Find(&batch).Error; err != nil {
			fail(c, 500, "读取费用分析摘要失败")
			return
		}
		for _, row := range batch {
			var entry analysisSummary
			if err := json.Unmarshal([]byte(row.Data), &entry); err != nil {
				fail(c, 500, "请求摘要损坏")
				return
			}
			collector.add(entry, row.CreatedAt)
		}
		report.Sampled += len(batch)
		if len(batch) < n {
			break
		}
		beforeID = batch[n-1].ID
	}
	report.Truncated = report.Truncated || report.Sampled >= min(limit, requestAnalysisLimit)
	collector.finish(&report)
	c.Header("Cache-Control", "no-store")
	c.JSON(200, report)
}

func percent(part, total int64) float64 {
	if total == 0 {
		return 0
	}
	return math.Round(float64(part)*1000/float64(total)) / 10
}
