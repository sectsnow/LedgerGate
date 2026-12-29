package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const accountingBatchSize = 100

// AccountingRetry 仅保存恢复账务汇总所需字段，不持久化请求正文、响应正文或凭据。
type AccountingRetry struct {
	RequestID string `gorm:"primaryKey;size:100"`
	Payload   string `gorm:"type:text;not null"`
	CreatedAt time.Time
	QueuedAt  time.Time `gorm:"autoCreateTime;index"`
}

// AccountingReceipt 用请求编号标记已原子入账的请求，防止重复结算。
type AccountingReceipt struct {
	RequestID string    `gorm:"primaryKey;size:100"`
	AppliedAt time.Time `gorm:"index"`
}

type accountingSnapshot struct {
	Log      accountingLogSnapshot       `json:"log"`
	Attempts []accountingAttemptSnapshot `json:"attempts"`
}

type accountingLogSnapshot struct {
	CNYMicros          *int64    `json:"cny_micros,omitempty"`
	CNYPartial         bool      `json:"cny_partial,omitempty"`
	RequestID          string    `json:"request_id"`
	KeyID              uint      `json:"key_id"`
	ChannelID          uint      `json:"channel_id"`
	Model              string    `json:"model"`
	ChannelName        string    `json:"channel_name"`
	Status             int       `json:"status"`
	Attempts           int       `json:"attempts"`
	InputTokens        int64     `json:"input_tokens"`
	OutputTokens       int64     `json:"output_tokens"`
	CacheReadTokens    int64     `json:"cache_read_tokens"`
	CacheWriteTokens   int64     `json:"cache_write_tokens"`
	CacheWrite1hTokens int64     `json:"cache_write_1h_tokens"`
	CostMicros         int64     `json:"cost_micros"`
	CostStatus         string    `json:"cost_status"`
	UsageRecorded      bool      `json:"usage_recorded"`
	CacheReadRecorded  bool      `json:"cache_read_recorded"`
	CacheWriteRecorded bool      `json:"cache_write_recorded"`
	MetricsVersion     int       `json:"metrics_version"`
	DurationMS         int64     `json:"duration_ms"`
	CreatedAt          time.Time `json:"created_at"`
	FirstTokenMS       *int64    `json:"first_token_ms,omitempty"`
	FirstContentMS     *int64    `json:"first_content_ms,omitempty"`
	GenerationMS       *int64    `json:"generation_ms,omitempty"`
}

type accountingAttemptSnapshot struct {
	CNYMicros    *int64    `json:"cny_micros,omitempty"`
	CNYRate      *float64  `json:"cny_rate,omitempty"`
	CNYStale     bool      `json:"cny_stale,omitempty"`
	GroupID      uint      `json:"group_id"`
	AccountID    uint      `json:"account_id"`
	Currency     string    `json:"currency"`
	ChannelID    uint      `json:"channel_id"`
	ChannelName  string    `json:"channel_name"`
	Model        string    `json:"model"`
	StartedAt    time.Time `json:"started_at"`
	Status       int       `json:"status"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
	CacheRead    *int64    `json:"cache_read_tokens,omitempty"`
	CostMicros   *int64    `json:"cost_micros,omitempty"`
	FirstTokenMS *int64    `json:"first_token_ms,omitempty"`
}

func accountingSnapshotFor(log RequestLog, attempts []requestAttempt) accountingSnapshot {
	snapshot := accountingSnapshot{Log: accountingLogSnapshot{
		RequestID: log.RequestID, KeyID: log.KeyID, ChannelID: log.ChannelID, Model: log.Model,
		ChannelName: log.ChannelName, Status: log.Status, Attempts: log.Attempts,
		InputTokens: log.InputTokens, OutputTokens: log.OutputTokens, CacheReadTokens: log.CacheReadTokens,
		CacheWriteTokens: log.CacheWriteTokens, CacheWrite1hTokens: log.CacheWrite1hTokens,
		CNYMicros: log.CNYMicros, CNYPartial: log.CNYPartial, CostMicros: log.CostMicros, CostStatus: log.CostStatus, UsageRecorded: log.UsageRecorded && log.UsageWarning == "",
		CacheReadRecorded: log.CacheReadRecorded, CacheWriteRecorded: log.CacheWriteRecorded,
		MetricsVersion: log.MetricsVersion, DurationMS: log.DurationMS,
		CreatedAt: log.CreatedAt, FirstTokenMS: log.FirstTokenMS, FirstContentMS: log.FirstContentMS, GenerationMS: log.GenerationMS,
	}, Attempts: make([]accountingAttemptSnapshot, 0, len(attempts))}
	for _, attempt := range attempts {
		snapshot.Attempts = append(snapshot.Attempts, accountingAttemptSnapshot{
			GroupID: attempt.groupID, AccountID: attempt.accountID, Currency: attempt.currency,
			ChannelID: attempt.ChannelID, ChannelName: attempt.ChannelName, Model: attempt.Model,
			StartedAt: attempt.StartedAt, Status: attempt.Status, InputTokens: attempt.InputTokens,
			OutputTokens: attempt.OutputTokens, CacheRead: attempt.CacheReadTokens, CostMicros: attempt.CostMicros,
			CNYMicros: attempt.CNYMicros, CNYRate: attempt.CNYRate, CNYStale: attempt.CNYStale, FirstTokenMS: attempt.FirstTokenMS,
		})
	}
	return snapshot
}

func (snapshot accountingSnapshot) requestLog() RequestLog {
	value := snapshot.Log
	return RequestLog{RequestID: value.RequestID, KeyID: value.KeyID, ChannelID: value.ChannelID,
		Model: value.Model, ChannelName: value.ChannelName, Status: value.Status, Attempts: value.Attempts,
		InputTokens: value.InputTokens, OutputTokens: value.OutputTokens, CacheReadTokens: value.CacheReadTokens,
		CacheWriteTokens: value.CacheWriteTokens, CacheWrite1hTokens: value.CacheWrite1hTokens,
		CNYMicros: value.CNYMicros, CNYPartial: value.CNYPartial, CostMicros: value.CostMicros, CostStatus: value.CostStatus, UsageRecorded: value.UsageRecorded,
		CacheReadRecorded: value.CacheReadRecorded, CacheWriteRecorded: value.CacheWriteRecorded,
		MetricsVersion: value.MetricsVersion, DurationMS: value.DurationMS,
		CreatedAt: value.CreatedAt, FirstTokenMS: value.FirstTokenMS, FirstContentMS: value.FirstContentMS, GenerationMS: value.GenerationMS}
}

func (snapshot accountingSnapshot) requestAttempts() []requestAttempt {
	attempts := make([]requestAttempt, 0, len(snapshot.Attempts))
	for _, value := range snapshot.Attempts {
		attempts = append(attempts, requestAttempt{groupID: value.GroupID, accountID: value.AccountID,
			currency: value.Currency, ChannelID: value.ChannelID, ChannelName: value.ChannelName,
			Model: value.Model, StartedAt: value.StartedAt, Status: value.Status, InputTokens: value.InputTokens,
			OutputTokens: value.OutputTokens, CacheReadTokens: value.CacheRead, CostMicros: value.CostMicros,
			CNYMicros: value.CNYMicros, CNYRate: value.CNYRate, CNYStale: value.CNYStale, FirstTokenMS: value.FirstTokenMS})
	}
	return attempts
}

func (a *App) enqueueAccountingRetry(log RequestLog, attempts []requestAttempt) error {
	snapshot := accountingSnapshotFor(log, attempts)
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	row := AccountingRetry{RequestID: log.RequestID, Payload: string(raw), CreatedAt: time.Now()}
	if err := a.DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true}).Create(&row).Error; err != nil {
		a.accountingMu.Lock()
		if a.accountingRAM == nil {
			a.accountingRAM = map[string]accountingSnapshot{}
		}
		a.accountingRAM[log.RequestID] = snapshot
		a.accountingMu.Unlock()
		return err
	}
	return nil
}

func applyCoreAccounting(tx *gorm.DB, log *RequestLog, attempts []requestAttempt) error {
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&AccountingReceipt{RequestID: log.RequestID, AppliedAt: time.Now()})
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	if err := recordRequestUsage(tx, log); err != nil {
		return err
	}
	if err := debitKey(tx, log); err != nil {
		return err
	}
	if err := recordKeyUsage(tx, log); err != nil {
		return err
	}
	return recordAttemptUsage(tx, attempts)
}

func (a *App) commitCoreAccounting(ctx context.Context, log *RequestLog, attempts []requestAttempt) error {
	return a.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return applyCoreAccounting(tx, log, attempts)
	})
}

func (a *App) applyAccountingRetry(ctx context.Context, requestID string) error {
	return a.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var retry AccountingRetry
		if err := tx.First(&retry, "request_id = ?", requestID).Error; err != nil {
			return err
		}
		var snapshot accountingSnapshot
		if err := json.Unmarshal([]byte(retry.Payload), &snapshot); err != nil {
			return err
		}
		if snapshot.Log.RequestID != requestID || snapshot.Log.CreatedAt.IsZero() {
			return errors.New("补记快照缺少有效的请求标识或开始时间")
		}
		settled := snapshot.requestLog()
		attempts := snapshot.requestAttempts()
		if err := applyCoreAccounting(tx, &settled, attempts); err != nil {
			return err
		}
		return tx.Delete(&retry).Error
	})
}

func (a *App) retryAccounting(ctx context.Context) error {
	a.accountingMu.Lock()
	queued := make(map[string]accountingSnapshot, min(accountingBatchSize, len(a.accountingRAM)))
	for id, snapshot := range a.accountingRAM {
		queued[id] = snapshot
		if len(queued) == accountingBatchSize {
			break
		}
	}
	a.accountingMu.Unlock()
	for id, snapshot := range queued {
		raw, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		row := AccountingRetry{RequestID: id, Payload: string(raw), CreatedAt: time.Now()}
		if err := a.DB.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
		a.accountingMu.Lock()
		delete(a.accountingRAM, id)
		a.accountingMu.Unlock()
	}
	var retries []AccountingRetry
	if err := a.DB.WithContext(ctx).Select("request_id").Order("queued_at").Limit(accountingBatchSize).Find(&retries).Error; err != nil {
		return err
	}
	var failures []error
	for _, retry := range retries {
		if err := a.applyAccountingRetry(ctx, retry.RequestID); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// 保留原始入队时间。暂时无法处理的请求排到队尾，防止整批失败阻塞后面的请求。
			moveErr := a.DB.WithContext(ctx).Model(&AccountingRetry{}).Where("request_id = ?", retry.RequestID).Update("queued_at", time.Now()).Error
			failures = append(failures, fmt.Errorf("请求 %s: %w", retry.RequestID, errors.Join(err, moveErr)))
		}
	}
	return errors.Join(failures...)
}

func (a *App) retryAccountingLogged(ctx context.Context) {
	if err := a.retryAccounting(ctx); err != nil && ctx.Err() == nil {
		slog.Error("请求用量补记失败", "error", err)
	}
	if err := a.checkPendingBudgetAlerts(ctx, time.Now()); err != nil && ctx.Err() == nil {
		slog.Error("跨周期预算告警检查失败", "error", err)
	}
}
