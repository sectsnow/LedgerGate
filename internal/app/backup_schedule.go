package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const automaticBackupTask = "backup"
const automaticBackupName = "ledgergate-automatic-20060102-150405.000000000.lgb"

type BackupSchedule struct {
	ID             uint      `json:"-" gorm:"primaryKey"`
	Enabled        bool      `json:"enabled"`
	Clock          string    `json:"clock"`
	Keep           int       `json:"keep"`
	PasswordCipher string    `json:"-"`
	EnabledAt      time.Time `json:"-"`
}

type automaticBackupFile struct {
	Name      string    `json:"name"`
	Bytes     int64     `json:"bytes"`
	CreatedAt time.Time `json:"created_at"`
}

func (a *App) loadBackupSchedule() (BackupSchedule, error) {
	var schedule BackupSchedule
	err := a.DB.First(&schedule, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return BackupSchedule{ID: 1, Clock: "03:00", Keep: 7}, nil
	}
	return schedule, err
}

func (a *App) automaticBackupDir() string {
	return filepath.Join(a.dataDir, "backups", "automatic")
}

func listAutomaticBackups(dir string) ([]automaticBackupFile, error) {
	files := []automaticBackupFile{}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		created, err := time.Parse(automaticBackupName, entry.Name())
		if err != nil || created.Format(automaticBackupName) != entry.Name() || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files = append(files, automaticBackupFile{Name: entry.Name(), Bytes: info.Size(), CreatedAt: created})
	}
	slices.SortFunc(files, func(a, b automaticBackupFile) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return files, nil
}

func (a *App) automaticBackupStatus(c *gin.Context) {
	schedule, err := a.loadBackupSchedule()
	if err != nil {
		fail(c, 500, "读取自动备份计划失败")
		return
	}
	files, err := listAutomaticBackups(a.automaticBackupDir())
	if err != nil {
		fail(c, 500, "读取自动备份列表失败")
		return
	}
	var task SyncTask
	if err := a.DB.First(&task, "name = ?", automaticBackupTask).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		fail(c, 500, "读取自动备份状态失败")
		return
	}
	c.JSON(200, object{"schedule": schedule, "has_password": schedule.PasswordCipher != "", "task": task, "files": files})
}

func (a *App) saveBackupSchedule(c *gin.Context) {
	var input struct {
		Enabled       bool   `json:"enabled"`
		Clock         string `json:"clock"`
		Keep          int    `json:"keep"`
		Password      string `json:"password"`
		ClearPassword bool   `json:"clear_password"`
	}
	if c.ShouldBindJSON(&input) != nil || input.Keep < 1 || input.Keep > 90 || (input.Password != "" && (len(input.Password) < 12 || len(input.Password) > 256 || input.ClearPassword)) {
		fail(c, 400, "备份时间须为 HH:MM，保留 1–90 份，密码须为 12–256 字节")
		return
	}
	if clock, err := time.Parse("15:04", input.Clock); err != nil || clock.Format("15:04") != input.Clock {
		fail(c, 400, "备份时间须为 HH:MM")
		return
	}
	if !a.backupMu.TryLock() {
		fail(c, 409, "正在处理备份，请稍后保存")
		return
	}
	defer a.backupMu.Unlock()
	schedule, err := a.loadBackupSchedule()
	if err != nil {
		fail(c, 500, "读取自动备份计划失败")
		return
	}
	if input.Enabled && (!schedule.Enabled || schedule.Clock != input.Clock) {
		schedule.EnabledAt = time.Now()
	}
	schedule.Enabled, schedule.Clock, schedule.Keep = input.Enabled, input.Clock, input.Keep
	if input.Password != "" {
		schedule.PasswordCipher = a.seal(input.Password)
	}
	if input.ClearPassword {
		schedule.PasswordCipher = ""
	}
	if schedule.Enabled && schedule.PasswordCipher == "" {
		fail(c, 400, "启用自动备份前须设置备份密码")
		return
	}
	if err := a.DB.Save(&schedule).Error; err != nil {
		fail(c, 500, "保存自动备份计划失败")
		return
	}
	c.JSON(200, object{"ok": true})
}

func automaticBackupSlot(schedule BackupSchedule, now time.Time) time.Time {
	clock, err := time.Parse("15:04", schedule.Clock)
	if err != nil {
		return time.Time{}
	}
	slot := usageDay(now).Add(time.Duration(clock.Hour())*time.Hour + time.Duration(clock.Minute())*time.Minute)
	if slot.After(now) {
		slot = slot.AddDate(0, 0, -1)
	}
	return slot
}

func automaticBackupDue(schedule BackupSchedule, task SyncTask, now time.Time) bool {
	slot := automaticBackupSlot(schedule, now)
	return schedule.Enabled && schedule.PasswordCipher != "" && !slot.IsZero() && !slot.Before(schedule.EnabledAt) && (task.LastSuccessAt == nil || task.LastSuccessAt.Before(slot)) &&
		(task.Error == "" || task.FinishedAt == nil || now.Sub(*task.FinishedAt) >= time.Hour)
}

func (a *App) syncAutomaticBackup(ctx context.Context) {
	if !a.backupMu.TryLock() {
		return
	}
	defer a.backupMu.Unlock()
	schedule, err := a.loadBackupSchedule()
	if err != nil || !schedule.Enabled || a.setupRequired() {
		return
	}
	var task SyncTask
	if err := a.DB.First(&task, "name = ?", automaticBackupTask).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return
	}
	now := time.Now()
	a.checkBackupOverdue(schedule, task, now)
	if automaticBackupDue(schedule, task, now) {
		if err := a.saveAutomaticBackup(ctx, schedule); err != nil {
			slog.Error("自动备份失败", "error", err)
		}
	}
}

func (a *App) runAutomaticBackup(c *gin.Context) {
	if !a.backupMu.TryLock() {
		fail(c, 409, "正在处理备份，请稍后重试")
		return
	}
	defer a.backupMu.Unlock()
	schedule, err := a.loadBackupSchedule()
	if err != nil {
		fail(c, 500, "读取自动备份计划失败")
		return
	}
	if schedule.PasswordCipher == "" {
		fail(c, 400, "请先保存备份密码")
		return
	}
	if err := a.saveAutomaticBackup(c.Request.Context(), schedule); err != nil {
		fail(c, 500, err.Error())
		return
	}
	c.JSON(200, object{"ok": true})
}

func (a *App) saveAutomaticBackup(ctx context.Context, schedule BackupSchedule) (resultErr error) {
	a.startSyncTask(automaticBackupTask)
	summary := "备份失败"
	defer func() {
		a.finishSyncTask(automaticBackupTask, resultErr, summary)
		if resultErr != nil && ctx.Err() == nil {
			a.alertBackup("backup_failed", automaticBackupSlot(schedule, time.Now()))
		}
	}()
	password, err := a.unseal(schedule.PasswordCipher)
	if err != nil {
		return err
	}
	dir := a.automaticBackupDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("创建自动备份目录失败：%w", err)
	}
	workspace, err := os.MkdirTemp(dir, ".pending-")
	if err != nil {
		return fmt.Errorf("创建自动备份临时目录失败：%w", err)
	}
	defer os.RemoveAll(workspace)
	archive := filepath.Join(workspace, "backup.lgb")
	if err := a.writeEncryptedBackup(ctx, workspace, archive, password); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	name := time.Now().UTC().Format(automaticBackupName)
	if err := os.Rename(archive, filepath.Join(dir, name)); err != nil {
		return fmt.Errorf("保存自动备份失败：%w", err)
	}
	summary = "已创建 " + name
	files, err := listAutomaticBackups(dir)
	if err == nil {
		for _, file := range files[min(max(schedule.Keep, 1), len(files)):] {
			if removeErr := os.Remove(filepath.Join(dir, file.Name)); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				err = errors.Join(err, removeErr)
			}
		}
	}
	if err != nil {
		summary += "，清理旧自动备份失败"
		slog.Warn("清理旧自动备份失败", "error", err)
	}
	return nil
}

func (a *App) openAutomaticBackup(c *gin.Context) (*os.File, time.Time) {
	name := c.Param("name")
	stamp, err := time.Parse(automaticBackupName, name)
	if err != nil || stamp.Format(automaticBackupName) != name || strings.ContainsAny(name, "/\\") {
		fail(c, 404, "自动备份不存在")
		return nil, time.Time{}
	}
	path := filepath.Join(a.automaticBackupDir(), name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		fail(c, 404, "自动备份不存在")
		return nil, time.Time{}
	}
	file, err := os.Open(path)
	if err != nil {
		fail(c, 404, "无法打开自动备份")
		return nil, time.Time{}
	}
	return file, stamp
}

func (a *App) downloadAutomaticBackup(c *gin.Context) {
	file, stamp := a.openAutomaticBackup(c)
	if file == nil {
		return
	}
	name := c.Param("name")
	defer file.Close()
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeContent(c.Writer, c.Request, name, stamp, file)
}
