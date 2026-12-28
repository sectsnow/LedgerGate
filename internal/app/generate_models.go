package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type generationFailure struct {
	ChannelID uint   `json:"channel_id"`
	Name      string `json:"name"`
	Message   string `json:"message"`
}

type modelGenerationResult struct {
	CreatedModels  int                 `json:"created_models"`
	AddedRoutes    int                 `json:"added_routes"`
	ExistingRoutes int                 `json:"existing_routes"`
	SyncedChannels int                 `json:"synced_channels"`
	Failures       []generationFailure `json:"failures"`
}

type channelModelResult struct {
	Channel  Channel
	Models   []string
	Error    error
	Synced   bool
	Complete bool
}

func (a *App) generateModelGroups(c *gin.Context) {
	var input struct {
		ChannelIDs     []uint `json:"channel_ids"`
		UseSavedModels bool   `json:"use_saved_models"`
	}
	if c.ShouldBindJSON(&input) != nil || len(input.ChannelIDs) == 0 || len(input.ChannelIDs) > 100 {
		fail(c, 400, "请选择 1–100 条渠道")
		return
	}
	seen := map[uint]bool{}
	for _, id := range input.ChannelIDs {
		if id == 0 || seen[id] {
			fail(c, 400, "渠道 ID 无效或重复")
			return
		}
		seen[id] = true
	}
	channels := []Channel{}
	if err := enabledChannels(a.DB).Where("channels.id IN ?", input.ChannelIDs).Order("id").Find(&channels).Error; err != nil {
		fail(c, 500, "读取渠道失败")
		return
	}
	if len(channels) != len(input.ChannelIDs) {
		fail(c, 400, "部分渠道不存在或已停用，请刷新后重新选择")
		return
	}

	// 在事务外获取上游清单，保存清单和路由时使用同一事务。
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Minute)
	defer cancel()
	results := make([]channelModelResult, len(channels))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(4, len(channels)) {
		workers.Go(func() {
			for i := range jobs {
				channel := channels[i]
				result := channelModelResult{Channel: channel}
				if input.UseSavedModels && channel.Models != "" {
					result.Models, result.Error = readChannelModels(channel.Models)
				} else {
					result.Synced = true
					result.Models, result.Complete, result.Error = a.availableChannelModels(ctx, channel)
				}
				results[i] = result
			}
		})
	}
	for i := range channels {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	if c.Request.Context().Err() != nil {
		return
	}

	result := modelGenerationResult{Failures: []generationFailure{}}
	var removedRouteIDs []uint
	err := a.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		for i := range results {
			row := &results[i]
			if row.Error != nil {
				continue
			}
			var current Channel
			err := enabledChannels(tx).First(&current, row.Channel.ID).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("读取渠道最新配置失败")
			}
			matches := channelModelRevision(current) == channelModelRevision(row.Channel)
			if row.Synced {
				matches = channelModelSyncMatches(current, row.Channel, row.Models)
			}
			if err != nil || !matches {
				row.Error = errors.New("渠道配置已变更，请重新选择并生成")
				continue
			}
			if len(row.Models) == 0 {
				row.Error = errors.New("渠道模型列表为空，未生成路由")
				continue
			}
			if row.Synced {
				ids, err := saveSyncedChannelModels(tx, current, row.Models, row.Complete)
				if errors.Is(err, errIncompleteModelList) {
					row.Error = err
					continue
				}
				if err != nil {
					return errors.New("保存模型列表和路由失败")
				}
				removedRouteIDs = append(removedRouteIDs, ids...)
				result.SyncedChannels++
			}
		}

		groups := []*Group{}
		if err := tx.Preload("Routes").Find(&groups).Error; err != nil {
			return errors.New("读取已有模型路由失败")
		}
		byName := map[string]*Group{}
		for _, group := range groups {
			byName[group.Name] = group
		}
		for _, synced := range results {
			channel := synced.Channel
			if synced.Error != nil {
				result.Failures = append(result.Failures, generationFailure{ChannelID: channel.ID, Name: channel.Name, Message: synced.Error.Error()})
				continue
			}
			for _, model := range synced.Models {
				group := byName[model]
				if group == nil {
					group = &Group{Name: model, Strategy: "manual"}
					if err := tx.Omit("Routes").Create(group).Error; err != nil {
						return errors.New("创建模型失败，请重试")
					}
					byName[model] = group
					result.CreatedModels++
				}
				exists, priority := false, 0
				for _, route := range group.Routes {
					if route.ChannelID == channel.ID && route.Model == model {
						exists = true
					}
					priority = max(priority, route.Priority+1)
				}
				if exists {
					result.ExistingRoutes++
					continue
				}
				if len(group.Routes) >= 100 || priority > 10000 {
					return fmt.Errorf("模型“%s”的路由数量或优先级达到上限，请调整后重试", model)
				}
				route := Route{GroupID: group.ID, ChannelID: channel.ID, Model: model, Weight: 1, Priority: priority}
				if err := tx.Create(&route).Error; err != nil {
					return errors.New("保存模型路由失败，请重试")
				}
				group.Routes = append(group.Routes, route)
				if group.Strategy == "manual" && group.ActiveRouteID == 0 && len(group.Routes) == 1 {
					group.ActiveRouteID = route.ID
					if err := tx.Model(group).Update("active_route_id", route.ID).Error; err != nil {
						return errors.New("保存手动路由选择失败，请重试")
					}
				}
				result.AddedRoutes++
			}
		}
		return nil
	})
	if err != nil {
		fail(c, 409, err.Error())
		return
	}
	a.invalidateGatewayConfig()
	a.mu.Lock()
	if result.AddedRoutes > 0 {
		clear(a.weights)
	} else {
		for _, id := range removedRouteIDs {
			delete(a.weights, id)
		}
	}
	a.mu.Unlock()
	c.JSON(200, result)
}
