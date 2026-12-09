package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ledgergate/internal/backup"

	"github.com/gin-gonic/gin"
)

func (a *App) createBackup(c *gin.Context) {
	var input struct {
		Password string `json:"password"`
	}
	if c.ShouldBindJSON(&input) != nil || len(input.Password) < 12 || len(input.Password) > 256 {
		fail(c, 400, "备份密码须为 12–256 字节")
		return
	}
	if !a.backupMu.TryLock() {
		fail(c, 409, "正在创建备份，请稍后重试")
		return
	}
	defer a.backupMu.Unlock()
	dir, err := os.MkdirTemp(a.dataDir, ".backup-")
	if err != nil {
		fail(c, 500, "创建备份临时目录失败")
		return
	}
	defer os.RemoveAll(dir)
	archive := filepath.Join(dir, "backup.lgb")
	if err := a.writeEncryptedBackup(c.Request.Context(), dir, archive, input.Password); err != nil {
		fail(c, 500, err.Error())
		return
	}
	c.Header("Content-Type", "application/octet-stream")
	c.FileAttachment(archive, fmt.Sprintf("ledgergate-%s.lgb", time.Now().UTC().Format("20060102-150405")))
}

func (a *App) writeEncryptedBackup(ctx context.Context, dir, archive, password string) error {
	a.authMu.RLock()
	defer a.authMu.RUnlock()
	database := filepath.Join(dir, "ledgergate.db")
	if err := a.DB.WithContext(ctx).Exec("VACUUM INTO ?", database).Error; err != nil {
		return fmt.Errorf("创建数据库快照失败，请检查剩余空间：%w", err)
	}
	files := map[string]io.Reader{}
	for _, name := range []string{"ledgergate.db", "master.key", "admin-password"} {
		if name == "admin-password" && a.adminPassword != "" {
			files[name] = strings.NewReader(a.adminPassword + "\n")
			continue
		}
		file := filepath.Join(a.dataDir, name)
		if name == "ledgergate.db" {
			file = database
		}
		info, statErr := os.Stat(file)
		if statErr != nil {
			return fmt.Errorf("无法访问备份文件 %s：%w", name, statErr)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("备份文件 %s 不是普通文件", name)
		}
		if info.Size() > backup.Limit {
			return fmt.Errorf("备份文件 %s 当前 %.2f MiB，超过 4 GiB 上限", name, float64(info.Size())/(1<<20))
		}
		data, readErr := os.Open(file)
		if readErr != nil {
			return fmt.Errorf("读取备份文件 %s 失败：%w", name, readErr)
		}
		defer data.Close()
		files[name] = data
	}
	output, err := os.OpenFile(archive, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("创建加密备份文件失败，请检查数据目录权限和剩余空间：%w", err)
	}
	err = backup.EncryptTo(backupOutput{ctx, output}, files, password)
	if err == nil {
		err = output.Sync()
	}
	closeErr := output.Close()
	if err != nil || closeErr != nil {
		return fmt.Errorf("生成加密备份失败：%w", errors.Join(err, closeErr))
	}
	return nil
}

type backupOutput struct {
	context.Context
	io.Writer
}

func (output backupOutput) Write(data []byte) (int, error) {
	if err := output.Err(); err != nil {
		return 0, err
	}
	return output.Writer.Write(data)
}
