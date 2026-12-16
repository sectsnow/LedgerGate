package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"
)

type GatewayAlertState struct {
	Subject     string `gorm:"primaryKey"`
	Period      string
	Level       int
	LastEmitted time.Time
}

func (a *App) checkGatewayAlerts(ctx context.Context, now time.Time) error {
	return a.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var setting Setting
		if err := tx.First(&setting, 1).Error; err != nil {
			return err
		}
		if err := checkBudgetAlerts(tx, setting, now); err != nil {
			return err
		}
		groups := []Group{}
		if err := tx.Select("id", "name", "strategy", "active_route_id").Preload("Routes", func(db *gorm.DB) *gorm.DB {
			return db.Select("id", "group_id", "channel_id")
		}).Find(&groups).Error; err != nil || len(groups) == 0 {
			return err
		}
		channels := []Channel{}
		if err := enabledChannels(tx).Select("id", "account_id").Preload("Account", func(db *gorm.DB) *gorm.DB {
			return db.Select("id", "status", "checked_at", "interval_seconds", "block_empty", "balance")
		}).Find(&channels).Error; err != nil {
			return err
		}
		byID := make(map[uint]Channel, len(channels))
		for _, channel := range channels {
			byID[channel.ID] = channel
		}
		states := []GatewayAlertState{}
		if err := tx.Where("subject LIKE ?", "model:%").Find(&states).Error; err != nil {
			return err
		}
		bySubject := make(map[string]GatewayAlertState, len(states))
		for _, state := range states {
			bySubject[state.Subject] = state
		}
		for _, group := range groups {
			subject := fmt.Sprintf("model:%d", group.ID)
			state := bySubject[subject]
			state.Subject = subject
			if err := a.checkModelAlert(tx, setting, group, groupCandidates(group, byID), state, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func checkBudgetAlerts(tx *gorm.DB, setting Setting, now time.Time) error {
	keys := []APIKey{}
	if err := tx.Where("enabled AND (expires_at IS NULL OR julianday(expires_at) > julianday(?))", now).
		Where("budget_micros > 0 OR daily_budget_micros > 0 OR monthly_budget_micros > 0").Find(&keys).Error; err != nil || len(keys) == 0 {
		return err
	}
	usage, err := keyPeriodUsage(tx, now)
	if err != nil {
		return err
	}
	date := usageDay(now).Format("2006-01-02")
	for _, key := range keys {
		used := usage[key.ID]
		for _, limit := range []struct {
			name, label, period string
			budget              *int64
			amount              int64
		}{
			{"total", "累计", "total", key.BudgetMicros, key.UsedMicros},
			{"daily", "每日", date, key.DailyBudgetMicros, used[0]},
			{"monthly", "每月", date[:7], key.MonthlyBudgetMicros, used[1]},
		} {
			if err := emitBudgetAlert(tx, setting, now, key, limit.name, limit.label, limit.period, limit.budget, limit.amount); err != nil {
				return err
			}
		}
	}
	return nil
}

// 每个已触发的周期独立去重，晚到的旧账不能覆盖当前周期。兼容升级前仅以密钥和类型区分的记录。
func emitBudgetAlert(tx *gorm.DB, setting Setting, now time.Time, key APIKey, kind, label, period string, budget *int64, amount int64) error {
	if budget == nil || *budget <= 0 || amount < *budget-*budget/5 {
		return nil
	}
	level, event, description := 80, "gateway_budget_near", "接近预算"
	if amount >= *budget {
		level, event, description = 100, "gateway_budget_reached", "已达预算"
	}
	legacy := fmt.Sprintf("key:%d:%s", key.ID, kind)
	subject := legacy
	if kind != "total" {
		subject += ":" + period
	}
	statePeriod := fmt.Sprintf("%s:%d", period, *budget)
	var state GatewayAlertState
	if err := tx.Where("subject IN ? AND period = ? AND level >= ?", []string{subject, legacy}, statePeriod, level).Limit(1).Find(&state).Error; err != nil {
		return err
	}
	if state.Subject != "" {
		return nil
	}
	caption := label + "预算"
	if kind != "total" {
		caption += " · " + period
	}
	alert := Alert{Kind: event, Title: key.Name + " · " + label + description, Detail: fmt.Sprintf("已知费用估算 $%.6f / $%.6f（%s）", float64(amount)/1e6, float64(*budget)/1e6, caption)}
	if err := queueAlert(tx, setting, &alert, false); err != nil {
		return err
	}
	return tx.Save(&GatewayAlertState{Subject: subject, Period: statePeriod, Level: level, LastEmitted: now}).Error
}

func (a *App) checkPendingBudgetAlerts(ctx context.Context, now time.Time) error {
	db := a.DB.WithContext(ctx)
	var pending []KeyUsageDay
	if err := db.Select("key_id", "date").Where("budget_check_pending = 1").Find(&pending).Error; err != nil {
		return err
	}
	var failures []error
	for _, row := range pending {
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := checkSettledBudgetAlerts(tx, row, now); err != nil {
				return err
			}
			return tx.Model(&row).Update("budget_check_pending", false).Error
		})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// 请求跨日结算时，补查分钟巡检已经跳过的周期。
func checkSettledBudgetAlerts(tx *gorm.DB, row KeyUsageDay, now time.Time) error {
	var key APIKey
	if err := tx.Where("id = ? AND enabled AND (expires_at IS NULL OR julianday(expires_at) > julianday(?))", row.KeyID, now).Limit(1).Find(&key).Error; err != nil || key.ID == 0 {
		return err
	}
	date := row.Date
	if len(date) != len("2006-01-02") {
		return errors.New("待检查的预算日期无效")
	}
	month := date[:7]
	closedMonth := month != usageDay(now).Format("2006-01")
	if key.DailyBudgetMicros == nil && (!closedMonth || key.MonthlyBudgetMicros == nil) {
		return nil
	}
	var setting Setting
	if err := tx.First(&setting, 1).Error; err != nil {
		return err
	}
	var sums struct{ Daily, Monthly int64 }
	if err := tx.Model(&KeyUsageDay{}).Where("key_id = ? AND date BETWEEN ? AND ?", key.ID, month+"-01", month+"-31").
		Select("COALESCE(SUM(CASE WHEN date = ? THEN cost_micros ELSE 0 END),0) AS daily, COALESCE(SUM(cost_micros),0) AS monthly", date).Scan(&sums).Error; err != nil {
		return err
	}
	if err := emitBudgetAlert(tx, setting, now, key, "daily", "每日", date, key.DailyBudgetMicros, sums.Daily); err != nil {
		return err
	}
	if closedMonth {
		return emitBudgetAlert(tx, setting, now, key, "monthly", "每月", month, key.MonthlyBudgetMicros, sums.Monthly)
	}
	return nil
}

func (a *App) checkModelAlert(tx *gorm.DB, setting Setting, group Group, candidates []candidate, state GatewayAlertState, now time.Time) error {
	a.mu.Lock()
	lastSuccess := a.lastGroupSuccess[group.ID]
	ready := false
	for _, item := range candidates {
		channel, route := a.health[item.Channel.ID], a.routeHealth[item.Route.ID]
		if !blockedOnBalance(item.Channel.Account, now) && !now.Before(channel.Until) && !now.Before(route.Until) && !channel.Probing && !route.Probing {
			ready = true
			break
		}
	}
	a.mu.Unlock()
	switch {
	case len(candidates) == 0 || ready && state.Level == 1:
		if state.Level != 0 {
			return tx.Delete(&state).Error
		}
	case ready && state.Level == 2 && lastSuccess.After(state.LastEmitted):
		if err := queueAlert(tx, setting, &Alert{Kind: "model_recovered", Title: group.Name + " · 模型已恢复", Detail: "实际网关请求已成功完成"}, false); err != nil {
			return err
		}
		return tx.Delete(&state).Error
	case !ready && state.Level < 2:
		state.Level++
		if state.Level == 2 {
			if err := queueAlert(tx, setting, &Alert{Kind: "model_unavailable", Title: group.Name + " · 模型暂无可用路由", Detail: "连续两次检查均无可用成员，请查看模型路由状态"}, false); err != nil {
				return err
			}
			state.LastEmitted = now
		}
		return tx.Save(&state).Error
	}
	return nil
}

func (a *App) noteGatewaySuccess(group Group, item candidate, recovered bool) {
	now := time.Now()
	a.mu.Lock()
	if a.lastGroupSuccess == nil {
		a.lastGroupSuccess = map[uint]time.Time{}
	}
	a.lastGroupSuccess[group.ID] = now
	a.mu.Unlock()
	if !recovered {
		return
	}
	var accountID uint
	if item.Channel.AccountID != nil {
		accountID = *item.Channel.AccountID
	}
	if err := a.DB.Transaction(func(tx *gorm.DB) error {
		var setting Setting
		if err := tx.First(&setting, 1).Error; err != nil {
			return err
		}
		subject := fmt.Sprintf("channel:%d:%d", item.Channel.ID, group.ID)
		var state GatewayAlertState
		if err := tx.Find(&state, "subject = ?", subject).Error; err != nil {
			return err
		}
		if now.Sub(state.LastEmitted) < time.Duration(setting.AlertCooldownMinutes)*time.Minute {
			return nil
		}
		if err := queueAlert(tx, setting, &Alert{AccountID: accountID, Kind: "channel_recovered", Title: item.Channel.Name + " · 渠道已恢复", Detail: "模型“" + group.Name + "”的实际网关请求已成功完成"}, false); err != nil {
			return err
		}
		return tx.Save(&GatewayAlertState{Subject: subject, LastEmitted: now}).Error
	}); err != nil {
		slog.Error("渠道恢复告警保存失败", "channel_id", item.Channel.ID, "error", err)
	}
}
