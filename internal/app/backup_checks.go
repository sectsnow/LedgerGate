package app

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"ledgergate/internal/backup"
)

func (a *App) backupOpenConfig() Config {
	a.authMu.RLock()
	defer a.authMu.RUnlock()
	if a.envPassword {
		return Config{AdminPassword: a.adminPassword}
	}
	return Config{}
}

func openBackupCopy(config Config) (*App, error) {
	staged, err := Open(config)
	if err != nil {
		return nil, errors.New("备份数据库无法打开或与当前版本不兼容")
	}
	if err := staged.validateEncryptedCredentials(); err != nil {
		_ = staged.Close()
		return nil, err
	}
	return staged, nil
}

func (a *App) validateEncryptedCredentials() error {
	for _, field := range []struct{ table, column string }{
		{"accounts", "token"}, {"accounts", "refresh_token"}, {"accounts", "password"}, {"accounts", "cookie"}, {"accounts", "login_extra"},
		{"channels", "api_key"}, {"api_keys", "token_cipher"},
		{"settings", "proxy_url"}, {"settings", "webhook_secret"}, {"settings", "telegram_token"},
		{"notification_channels", "url"}, {"notification_channels", "secret"}, {"notification_channels", "token"}, {"notification_channels", "send_key"}, {"notification_channels", "smtp_password"},
		{"channel_creations", "secret"}, {"backup_schedules", "password_cipher"},
	} {
		var values []string
		if err := a.DB.Table(field.table).Where(field.column+" <> ''").Pluck(field.column, &values).Error; err != nil {
			return errors.New("读取备份中的加密凭据失败")
		}
		for _, value := range values {
			if _, err := a.unseal(value); err != nil {
				return errors.New("备份中的加密凭据无法使用主密钥解密")
			}
		}
	}
	return nil
}

func finishBackupVerification(c *gin.Context, staged *App) {
	if err := staged.Close(); err != nil {
		fail(c, 500, "关闭校验副本失败")
		return
	}
	c.JSON(200, gin.H{"verified": true})
}

func (a *App) verifyAutomaticBackup(c *gin.Context) {
	if !a.restoreMu.TryLock() {
		fail(c, 409, "正在校验或恢复另一份备份")
		return
	}
	defer a.restoreMu.Unlock()
	if !a.backupMu.TryLock() {
		fail(c, 409, "正在处理备份，请稍后重试")
		return
	}
	defer a.backupMu.Unlock()
	file, _ := a.openAutomaticBackup(c)
	if file == nil {
		return
	}
	defer file.Close()
	schedule, err := a.loadBackupSchedule()
	if err != nil || schedule.PasswordCipher == "" {
		fail(c, 400, "未保存备份密码，请下载后使用原密码校验")
		return
	}
	password, err := a.unseal(schedule.PasswordCipher)
	if err != nil {
		fail(c, 400, "无法读取已保存的备份密码")
		return
	}
	dir, err := os.MkdirTemp(a.automaticBackupDir(), ".verify-")
	if err != nil {
		fail(c, 500, "无法创建校验目录")
		return
	}
	defer os.RemoveAll(dir)
	config := a.backupOpenConfig()
	config.DataDir = filepath.Join(dir, "incoming")
	if err := backup.RestoreReader(file, password, config.DataDir); err != nil {
		fail(c, 400, "备份校验失败，若已更改密码请下载后使用原密码校验")
		return
	}
	staged, err := openBackupCopy(config)
	if err != nil {
		fail(c, 400, err.Error())
		return
	}
	finishBackupVerification(c, staged)
}

// 逾期按北京时间计划点算，给首次执行留出一轮重试时间。
func (a *App) checkBackupOverdue(schedule BackupSchedule, task SyncTask, now time.Time) {
	slot := automaticBackupSlot(schedule, now.Add(-time.Hour))
	if schedule.Enabled && !slot.IsZero() && !slot.Before(schedule.EnabledAt) && (task.LastSuccessAt == nil || task.LastSuccessAt.Before(slot)) {
		a.alertBackup("backup_overdue", slot)
	}
}

func (a *App) alertBackup(kind string, slot time.Time) {
	subject := "backup:" + kind
	period := slot.Format("2006-01-02 15:04")
	title, detail := "自动备份失败", "请检查数据目录可用空间、权限和自动备份任务状态。"
	if kind == "backup_overdue" {
		title, detail = "自动备份逾期", "北京时间 "+period+" 的计划已逾期至少一小时，仍未成功备份。"
	}
	err := a.DB.Transaction(func(tx *gorm.DB) error {
		var state GatewayAlertState
		if err := tx.Find(&state, "subject = ?", subject).Error; err != nil {
			return err
		}
		if state.Period == period {
			return nil
		}
		var setting Setting
		if err := tx.First(&setting, 1).Error; err != nil {
			return err
		}
		if err := queueAlert(tx, setting, &Alert{Kind: kind, Title: title, Detail: detail}, false); err != nil {
			return err
		}
		return tx.Save(&GatewayAlertState{Subject: subject, Period: period, LastEmitted: time.Now()}).Error
	})
	if err != nil {
		slog.Error("备份告警保存失败", "kind", kind, "error", err)
	}
}
