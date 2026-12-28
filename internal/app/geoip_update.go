package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/oschwald/maxminddb-golang"
)

const geoIPDatabaseFile = "GeoIP-City.mmdb"
const geoIPDownloadURL = "https://github.com/P3TERX/GeoLite.mmdb/releases/latest/download/GeoLite2-City.mmdb"
const geoIPDownloadLimit = 256 << 20

var errGeoIPUpdating = errors.New("GeoIP 数据库正在更新，请稍后查看结果")

type geoIPStatus struct {
	Available    bool       `json:"available"`
	Updating     bool       `json:"updating"`
	Path         string     `json:"path"`
	Source       string     `json:"source"`
	BuildAt      *time.Time `json:"build_at"`
	UpdateDays   int        `json:"update_days"`
	UpdateTime   string     `json:"update_time"`
	NextUpdateAt *time.Time `json:"next_update_at"`
	Task         SyncTask   `json:"task"`
}

func geoIPClock(clock string) string {
	if clock == "" {
		return "04:00"
	}
	return clock
}

func nextGeoIPUpdate(options RuntimeOptions, task SyncTask, modified *time.Time, now time.Time) *time.Time {
	if options.GeoIPUpdateDays == 0 {
		return nil
	}
	if modified == nil && task.Error == "" {
		return &now
	}
	last := task.StartedAt
	if last == nil {
		last = modified
	}
	if last == nil {
		return &now
	}
	days := options.GeoIPUpdateDays
	if task.Error != "" {
		days = 1
	}
	clock, _ := time.Parse("15:04", geoIPClock(options.GeoIPUpdateTime))
	next := usageDay(*last).AddDate(0, 0, days).Add(time.Duration(clock.Hour()*60+clock.Minute()) * time.Minute)
	return &next
}

func (a *App) readGeoIPStatus() geoIPStatus {
	options := a.runtimeOptions()
	status := geoIPStatus{Path: filepath.Join(a.dataDir, geoIPDatabaseFile), Source: geoIPDownloadURL, UpdateDays: options.GeoIPUpdateDays, UpdateTime: geoIPClock(options.GeoIPUpdateTime)}
	status.Updating = !a.geoIPMu.TryLock()
	if !status.Updating {
		a.geoIPMu.Unlock()
	}
	a.DB.First(&status.Task, "name=?", "geoip")
	var modified *time.Time
	if db, err := maxminddb.Open(status.Path); err == nil {
		status.Available = strings.Contains(db.Metadata.DatabaseType, "City")
		if status.Available {
			build := time.Unix(int64(db.Metadata.BuildEpoch), 0).UTC()
			status.BuildAt = &build
			if info, err := os.Stat(status.Path); err == nil {
				stamp := info.ModTime()
				modified = &stamp
			}
		}
		db.Close()
	}
	status.NextUpdateAt = nextGeoIPUpdate(options, status.Task, modified, time.Now())
	return status
}

func (a *App) getGeoIPStatus(c *gin.Context) { c.JSON(200, a.readGeoIPStatus()) }

func (a *App) saveGeoIPSchedule(c *gin.Context) {
	var input struct {
		Days *int   `json:"update_days"`
		Time string `json:"update_time"`
	}
	if c.ShouldBindJSON(&input) != nil || input.Days == nil || input.Time == "" {
		fail(c, 400, "请填写更新间隔和北京时间")
		return
	}
	if err := validateGeoIPSchedule(*input.Days, input.Time); err != nil {
		fail(c, 400, err.Error())
		return
	}
	if err := a.updateRuntimeOptions(func() error {
		return a.DB.Model(&Setting{}).Where("id=1").Updates(map[string]any{"geo_ip_update_days": *input.Days, "geo_ip_update_time": input.Time}).Error
	}); err != nil {
		fail(c, 500, "保存 GeoIP 更新计划失败")
		return
	}
	c.JSON(200, a.readGeoIPStatus())
}

func (a *App) updateGeoIPDatabase(c *gin.Context) {
	if err := a.downloadGeoIPDatabase(c.Request.Context()); err != nil {
		if errors.Is(err, errGeoIPUpdating) {
			fail(c, 409, err.Error())
		} else {
			fail(c, 502, err.Error())
		}
		return
	}
	c.JSON(200, a.readGeoIPStatus())
}

func (a *App) syncGeoIPDatabase(ctx context.Context) {
	status := a.readGeoIPStatus()
	if status.Updating || status.NextUpdateAt == nil || status.NextUpdateAt.After(time.Now()) || ctx.Err() != nil {
		return
	}
	if err := a.downloadGeoIPDatabase(ctx); err != nil && !errors.Is(err, errGeoIPUpdating) && ctx.Err() == nil {
		slog.Warn("GeoIP 数据库更新失败，继续使用原文件", "error", err)
	}
}

func geoIPRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 || req.URL.Scheme != "https" {
		return errors.New("GeoIP 下载重定向无效")
	}
	switch req.URL.Hostname() {
	case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
		return nil
	default:
		return errors.New("GeoIP 下载重定向地址不受信任")
	}
}

func (a *App) downloadGeoIPDatabase(parent context.Context) (resultErr error) {
	if !a.geoIPMu.TryLock() {
		return errGeoIPUpdating
	}
	defer a.geoIPMu.Unlock()
	a.startSyncTask("geoip")
	summary := "更新失败，保留原数据库"
	defer func() { a.finishSyncTask("geoip", resultErr, summary) }()
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	base, err := a.httpClient(true)
	if err != nil {
		return err
	}
	client := *base
	client.CheckRedirect = geoIPRedirect
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, geoIPDownloadURL, nil)
	req.Header.Set("User-Agent", "LedgerGate-GeoIP-Updater")
	response, err := client.Do(req)
	if err != nil {
		return errors.New("GeoIP 下载连接失败或超时，请检查 GitHub 连通性及全局代理")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("GeoIP 下载失败（HTTP %d）", response.StatusCode)
	}
	if response.ContentLength > geoIPDownloadLimit {
		return errors.New("GeoIP 数据库超过 256 MiB 限制")
	}
	file, err := os.CreateTemp(a.dataDir, ".geoip-download-*")
	if err != nil {
		return errors.New("无法创建 GeoIP 下载文件")
	}
	defer os.Remove(file.Name())
	defer file.Close()
	size, err := io.Copy(file, io.LimitReader(response.Body, geoIPDownloadLimit+1))
	if err != nil || size == 0 || size > geoIPDownloadLimit {
		return errors.New("GeoIP 下载不完整或超过大小限制")
	}
	if err := file.Sync(); err != nil {
		return errors.New("GeoIP 下载文件写入失败")
	}
	if err := file.Close(); err != nil {
		return errors.New("GeoIP 下载文件关闭失败")
	}
	db, err := maxminddb.Open(file.Name())
	if err != nil {
		return errors.New("下载的文件不是有效的 GeoIP 数据库")
	}
	build := db.Metadata.BuildEpoch
	valid := strings.Contains(db.Metadata.DatabaseType, "City") && db.Metadata.IPVersion == 6 && build > 0
	if valid {
		valid = db.Verify() == nil
	}
	db.Close()
	if !valid {
		return errors.New("GeoIP 城市数据库完整性校验失败")
	}
	path := filepath.Join(a.dataDir, geoIPDatabaseFile)
	if current, err := maxminddb.Open(path); err == nil {
		previous := current.Metadata.BuildEpoch
		usable := strings.Contains(current.Metadata.DatabaseType, "City") && current.Verify() == nil
		current.Close()
		if usable && previous > build {
			return errors.New("镜像数据库比现用版本旧，已保留现用数据库")
		}
		if usable && previous == build {
			summary = "已是镜像提供的最新数据库"
			return nil
		}
	}
	if ctx.Err() != nil {
		return errors.New("GeoIP 更新已取消或超时")
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return errors.New("替换 GeoIP 数据库失败，已保留原文件")
	}
	summary = "更新完成，数据日期 " + time.Unix(int64(build), 0).UTC().Format("2006-01-02")
	return nil
}
