package app

import (
	"context"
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
			if limit.budget == nil || *limit.budget <= 0 || limit.amount < *limit.budget-*limit.budget/5 {
				continue
			}
			level, kind, label := 80, "gateway_budget_near", "接近预算"
			if limit.amount >= *limit.budget {
				level, kind, label = 100, "gateway_budget_reached", "已达预算"
			}
			subject := fmt.Sprintf("key:%d:%s", key.ID, limit.name)
			var state GatewayAlertState
			if err := tx.Find(&state, "subject = ?", subject).Error; err != nil {
				return err
			}
			period := fmt.Sprintf("%s:%d", limit.period, *limit.budget)
			if state.Period == period && state.Level >= level {
				continue
			}
			alert := Alert{Kind: kind, Title: key.Name + " · " + limit.label + label, Detail: fmt.Sprintf("已知费用估算 $%.6f / $%.6f（%s预算）", float64(limit.amount)/1e6, float64(*limit.budget)/1e6, limit.label)}
			if err := queueAlert(tx, setting, &alert, false); err != nil {
				return err
			}
			state = GatewayAlertState{Subject: subject, Period: period, Level: level, LastEmitted: now}
			if err := tx.Save(&state).Error; err != nil {
				return err
			}
		}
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
