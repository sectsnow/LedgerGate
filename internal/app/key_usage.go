package app

import (
	"context"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type KeyUsageDay struct {
	KeyID              uint   `json:"key_id" gorm:"primaryKey;autoIncrement:false"`
	Date               string `json:"date" gorm:"primaryKey;size:10"`
	Requests           int64  `json:"requests"`
	CostMicros         int64  `json:"cost_micros"`
	UnknownCosts       int64  `json:"unknown_costs"`
	PartialCosts       int64  `json:"partial_costs" gorm:"not null;default:0"`
	BudgetCheckPending bool   `json:"-" gorm:"not null;default:false;index:idx_key_usage_pending,where:budget_check_pending = 1"`
}
type keyTraffic struct {
	Active   int
	Accepted []time.Time
}

func keyUsage(tx *gorm.DB, id uint, now time.Time) (daily, monthly int64, err error) {
	today := usageDay(now).Format("2006-01-02")
	var row struct{ Daily, Monthly int64 }
	err = tx.Model(&KeyUsageDay{}).Where("key_id = ? AND date >= ? AND date <= ?", id, today[:7]+"-01", today).
		Select("COALESCE(SUM(CASE WHEN date = ? THEN cost_micros ELSE 0 END),0) AS daily, COALESCE(SUM(cost_micros),0) AS monthly", today).Scan(&row).Error
	return row.Daily, row.Monthly, err
}
func recordKeyUsage(tx *gorm.DB, log *RequestLog) error {
	if log.KeyID == 0 {
		return nil
	}
	row := KeyUsageDay{KeyID: log.KeyID, Date: usageDay(log.CreatedAt).Format("2006-01-02"), Requests: 1, CostMicros: log.CostMicros}
	if log.CostStatus == "unknown" {
		row.CostMicros = 0
		row.UnknownCosts = 1
	} else if log.CostStatus == "partial" {
		row.PartialCosts = 1
	}
	if err := incrementSummary(tx, &row, "key_usage_days", []clause.Column{{Name: "key_id"}, {Name: "date"}}, []string{"requests", "cost_micros", "unknown_costs", "partial_costs"}); err != nil {
		return err
	}
	if row.CostMicros > 0 && row.Date < usageDay(time.Now()).Format("2006-01-02") {
		return tx.Model(&row).Where("budget_check_pending = 0").Update("budget_check_pending", true).Error
	}
	return nil
}
func (a *App) admitKeyRequest(c *gin.Context, key APIKey) bool {
	status, reason, retry := a.keyLimit(c.Request.Context(), key, true)
	if status == 0 {
		return true
	}
	if retry != "" {
		c.Header("Retry-After", retry)
	}
	a.rejectGateway(c, key, status, reason)
	return false
}

// 模拟时仅查看当前窗口，既不占用并发名额，也不移动请求计数。
func (a *App) keyLimit(ctx context.Context, key APIKey, reserve bool) (int, string, string) {
	a.keyTrafficMu.Lock()
	defer a.keyTrafficMu.Unlock()
	now := time.Now()
	var daily, monthly int64
	if key.DailyBudgetMicros != nil || key.MonthlyBudgetMicros != nil {
		var err error
		daily, monthly, err = keyUsage(a.DB.WithContext(ctx), key.ID, now)
		if err != nil {
			return 503, "读取周期预算失败，请稍后重试", ""
		}
	}
	for _, limit := range []struct {
		budget *int64
		used   int64
		reset  time.Time
		label  string
	}{
		{key.DailyBudgetMicros, daily, usageDay(now).AddDate(0, 0, 1), "今日"},
		{key.MonthlyBudgetMicros, monthly, time.Date(usageDay(now).Year(), usageDay(now).Month()+1, 1, 0, 0, 0, 0, usageDay(now).Location()), "本月"},
	} {
		if limit.budget != nil && limit.used >= *limit.budget {
			return 429, "网关密钥已达到" + limit.label + "预算上限（北京时间周期）", strconv.Itoa(max(1, int(time.Until(limit.reset).Seconds())))
		}
	}
	if reserve && a.keyTraffic == nil {
		a.keyTraffic = map[uint]*keyTraffic{}
	}
	if reserve {
		for id, item := range a.keyTraffic {
			if item.Active == 0 && (len(item.Accepted) == 0 || now.Sub(item.Accepted[len(item.Accepted)-1]) >= time.Minute) {
				delete(a.keyTraffic, id)
			}
		}
	}
	traffic := a.keyTraffic[key.ID]
	if traffic == nil {
		traffic = &keyTraffic{}
		if reserve {
			a.keyTraffic[key.ID] = traffic
		}
	}
	if !reserve {
		snapshot := *traffic
		traffic = &snapshot
	}
	for len(traffic.Accepted) > 0 && now.Sub(traffic.Accepted[0]) >= time.Minute {
		traffic.Accepted = traffic.Accepted[1:]
	}
	if key.MaxConcurrent > 0 && traffic.Active >= key.MaxConcurrent {
		return 429, "网关密钥已达到并发请求上限", "1"
	}
	if key.RequestsPerMinute > 0 && len(traffic.Accepted) >= key.RequestsPerMinute {
		return 429, "网关密钥已达到每分钟请求上限", strconv.Itoa(max(1, int(time.Until(traffic.Accepted[0].Add(time.Minute)).Seconds())+1))
	}
	if reserve {
		traffic.Active++
		if key.RequestsPerMinute > 0 {
			traffic.Accepted = append(traffic.Accepted, now)
		}
	}
	return 0, "", ""
}
func (a *App) releaseKeyRequest(id uint) {
	a.keyTrafficMu.Lock()
	defer a.keyTrafficMu.Unlock()
	if row := a.keyTraffic[id]; row != nil {
		row.Active = max(0, row.Active-1)
	}
}
func keyPeriodUsage(db *gorm.DB, now time.Time) (map[uint][2]int64, error) {
	date := usageDay(now)
	today := date.Format("2006-01-02")
	var rows []struct {
		KeyID          uint
		Daily, Monthly int64
	}
	if err := db.Model(&KeyUsageDay{}).Where("date >= ? AND date <= ?", today[:7]+"-01", today).
		Select("key_id, SUM(CASE WHEN date = ? THEN cost_micros ELSE 0 END) AS daily, SUM(cost_micros) AS monthly", today).
		Group("key_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	usage := make(map[uint][2]int64, len(rows))
	for _, row := range rows {
		usage[row.KeyID] = [2]int64{row.Daily, row.Monthly}
	}
	return usage, nil
}

func (a *App) populateKeyUsage(keys []APIKey, now time.Time) error {
	if len(keys) == 0 {
		return nil
	}
	usage, err := keyPeriodUsage(a.DB, now)
	if err != nil {
		return err
	}
	date := usageDay(now)
	day := date.AddDate(0, 0, 1)
	month := time.Date(date.Year(), date.Month()+1, 1, 0, 0, 0, 0, day.Location())
	a.keyTrafficMu.Lock()
	defer a.keyTrafficMu.Unlock()
	for i := range keys {
		cost := usage[keys[i].ID]
		keys[i].DailyUsedMicros, keys[i].MonthlyUsedMicros = cost[0], cost[1]
		keys[i].DailyResetAt, keys[i].MonthlyResetAt = &day, &month
		if row := a.keyTraffic[keys[i].ID]; row != nil {
			keys[i].ActiveRequests = row.Active
		}
	}
	return nil
}
func (a *App) keyUsageHistory(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, ok := pathID(c)
	if !ok {
		return
	}
	var key APIKey
	if a.DB.First(&key, id).Error != nil {
		fail(c, 404, "密钥不存在")
		return
	}
	rows := []KeyUsageDay{}
	if err := a.DB.Where("key_id = ? AND date >= ?", id, usageDay(time.Now()).AddDate(0, 0, -89).Format("2006-01-02")).Order("date DESC").Limit(90).Find(&rows).Error; err != nil {
		fail(c, 500, "读取密钥用量失败")
		return
	}
	c.JSON(200, gin.H{"items": rows, "note": "北京时间请求开始日；仅统计启用此功能后的用量，未知费用不计入预算"})
}
