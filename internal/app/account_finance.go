package app

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type financeAccount struct {
	ActualCNY        *float64 `json:"actual_cny"`
	CNYDays          int      `json:"cny_days"`
	CNYKnown         int64    `json:"cny_known"`
	CNYMicros        int64    `json:"cny_micros"`
	AccountID        uint     `json:"account_id"`
	Name             string   `json:"name"`
	Currency         string   `json:"currency"`
	Balance          *float64 `json:"balance"`
	ForecastSamples  int      `json:"forecast_samples"`
	AverageDaily     *float64 `json:"average_daily"`
	ProjectedMonth   *float64 `json:"projected_month"`
	RemainingDays    *float64 `json:"remaining_days"`
	DepletionDate    string   `json:"depletion_date,omitempty"`
	Actual           *float64 `json:"actual"`
	ActualDays       int      `json:"actual_days"`
	Attempts         int64    `json:"attempts"`
	KnownCosts       int64    `json:"known_costs"`
	EstimatedMicros  int64    `json:"estimated_micros"`
	FirstAttemptDate string   `json:"first_attempt_date,omitempty"`
	Difference       *float64 `json:"difference"`
}

func accountForecast(row *financeAccount, total float64, now time.Time) {
	if row.ForecastSamples < 3 {
		return
	}
	day := usageDay(now)
	average := total / float64(row.ForecastSamples)
	monthDays := time.Date(day.Year(), day.Month()+1, 0, 0, 0, 0, 0, day.Location()).Day()
	row.AverageDaily = &average
	projected := average * float64(monthDays)
	if !math.IsInf(projected, 0) {
		row.ProjectedMonth = &projected
	}
	if row.Balance == nil || average <= 0 {
		return
	}
	remaining := max(*row.Balance, 0) / average
	if math.IsNaN(remaining) || math.IsInf(remaining, 0) {
		return
	}
	row.RemainingDays = &remaining
	if remaining < 365_000 {
		wholeDays, fraction := math.Modf(remaining)
		row.DepletionDate = now.In(day.Location()).AddDate(0, 0, int(wholeDays)).Add(time.Duration(fraction * float64(24*time.Hour))).Format("2006-01-02")
	}
}

func (a *App) accountFinance(c *gin.Context) {
	days, err := strconv.Atoi(c.DefaultQuery("days", "7"))
	if err != nil || days != 7 && days != 14 && days != 30 {
		fail(c, 400, "费用对账须选择 7、14 或 30 天")
		return
	}
	now := time.Now()
	today := usageDay(now)
	start := today.AddDate(0, 0, -days)
	todayDate, startDate := today.Format("2006-01-02"), start.Format("2006-01-02")
	forecastStart := today.AddDate(0, 0, -7).Format("2006-01-02")
	db := a.DB.WithContext(c.Request.Context())
	accounts, snapshots, err := loadAccountOverview(db, today.AddDate(0, 0, -30), now)
	if err != nil {
		fail(c, 500, "读取账户消费记录失败")
		return
	}
	var costs []struct {
		AccountID                                             uint
		Currency                                              string
		Attempts, KnownCosts, CostMicros, CNYMicros, CNYKnown int64
		FirstHour                                             int64
	}
	if err := db.Model(&RequestAttemptHour{}).Where("account_id <> 0 AND hour >= ? AND hour < ?", start.Unix(), today.Unix()).
		Select("account_id, currency, SUM(attempts) AS attempts, SUM(known_costs) AS known_costs, SUM(cost_micros) AS cost_micros, SUM(cny_micros) AS cny_micros, SUM(cny_known) AS cny_known, MIN(hour) AS first_hour").
		Group("account_id, currency").Scan(&costs).Error; err != nil {
		fail(c, 500, "读取网关费用估算失败")
		return
	}
	rows := make([]financeAccount, 0, len(accounts))
	indices := make(map[uint]int, len(accounts))
	for _, account := range accounts {
		indices[account.ID] = len(rows)
		rows = append(rows, financeAccount{AccountID: account.ID, Name: account.Name, Currency: strings.ToUpper(strings.TrimSpace(account.Currency)), Balance: account.Balance})
	}
	forecastTotals := make([]float64, len(rows))
	for _, snapshot := range snapshots {
		index, ok := indices[snapshot.AccountID]
		if !ok || snapshot.Date >= todayDate || snapshot.TodayDate != snapshot.Date || snapshot.TodayUsed == nil || *snapshot.TodayUsed < 0 || math.IsNaN(*snapshot.TodayUsed) || math.IsInf(*snapshot.TodayUsed, 0) {
			continue
		}
		row := &rows[index]
		if snapshot.Date >= startDate {
			row.Actual = sumKnown(row.Actual, *snapshot.TodayUsed)
			row.ActualDays++
			if snapshot.TodayCNY != nil {
				row.ActualCNY = sumKnown(row.ActualCNY, *snapshot.TodayCNY)
				row.CNYDays++
			}
		}
		if snapshot.Date >= forecastStart {
			forecastTotals[index] += *snapshot.TodayUsed
			row.ForecastSamples++
		}
	}
	for _, cost := range costs {
		if index, ok := indices[cost.AccountID]; ok && rows[index].Currency == cost.Currency {
			rows[index].Attempts, rows[index].KnownCosts, rows[index].EstimatedMicros = cost.Attempts, cost.KnownCosts, cost.CostMicros
			rows[index].CNYKnown, rows[index].CNYMicros = cost.CNYKnown, cost.CNYMicros
			rows[index].FirstAttemptDate = usageDay(time.Unix(cost.FirstHour, 0)).Format("2006-01-02")
		}
	}
	for index := range rows {
		row := &rows[index]
		accountForecast(row, forecastTotals[index], now)
		if row.Currency == "USD" && row.ActualDays == days && row.KnownCosts > 0 {
			value := *row.Actual - float64(row.EstimatedMicros)/1e6
			row.Difference = &value
		}
	}
	c.JSON(200, object{"start": startDate, "end": today.AddDate(0, 0, -1).Format("2006-01-02"), "days": days, "summaries": summarizeAccounts(accounts, snapshots, today, 30), "items": rows})
}
