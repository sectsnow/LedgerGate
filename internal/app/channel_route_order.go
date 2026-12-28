package app

import (
	"errors"
	"slices"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var errChannelRouteOrderChanged = errors.New("渠道模型路由已更新，请刷新后重试")

type expectedChannelRouteGroup struct {
	ID              uint   `json:"id"`
	Revision        string `json:"route_revision"`
	ChannelRouteIDs []uint `json:"channel_route_ids"`
}

type channelRouteOrderResult struct {
	ModelCount              int `json:"model_count"`
	ReorderedModels         int `json:"reordered_models"`
	MovedRoutes             int `json:"moved_routes"`
	SelectedModels          int `json:"selected_models"`
	UnavailableManualModels int `json:"unavailable_manual_models"`
}

func moveChannelRoutes(routes []Route, channelID uint, direction string) ([]uint, int) {
	var matching, other []uint
	for _, route := range routes {
		if route.ChannelID == channelID {
			matching = append(matching, route.ID)
		} else {
			other = append(other, route.ID)
		}
	}
	if direction == "bottom" {
		matching, other = other, matching
	}
	ordered := append(matching, other...)
	moved := 0
	for index, route := range routes {
		if route.ID != ordered[index] {
			moved++
		}
	}
	return ordered, moved
}

func (a *App) reorderChannelRoutes(c *gin.Context) {
	channelID, ok := pathID(c)
	if !ok {
		return
	}
	var input struct {
		Direction      string                      `json:"direction"`
		SelectManual   bool                        `json:"select_manual"`
		ExpectedGroups []expectedChannelRouteGroup `json:"expected_groups"`
	}
	if c.ShouldBindJSON(&input) != nil || (input.Direction != "top" && input.Direction != "bottom") || (input.SelectManual && input.Direction != "top") {
		fail(c, 400, "请提供有效的置顶或置底操作")
		return
	}
	if input.ExpectedGroups == nil {
		fail(c, 400, "模型路由预览不完整，请刷新后重试")
		return
	}
	expected := make(map[uint]expectedChannelRouteGroup, len(input.ExpectedGroups))
	for _, group := range input.ExpectedGroups {
		if group.ID == 0 || group.Revision == "" || len(group.ChannelRouteIDs) == 0 {
			fail(c, 400, "模型路由预览不完整，请刷新后重试")
			return
		}
		if _, duplicate := expected[group.ID]; duplicate {
			fail(c, 400, "模型路由预览包含重复模型")
			return
		}
		seen := map[uint]bool{}
		for _, routeID := range group.ChannelRouteIDs {
			if routeID == 0 || seen[routeID] {
				fail(c, 400, "渠道路由 ID 无效或重复")
				return
			}
			seen[routeID] = true
		}
		expected[group.ID] = group
	}
	result := channelRouteOrderResult{}
	changedGroups := map[uint]bool{}
	changedRouteIDs := map[uint]bool{}
	err := a.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		related := tx.Model(&Route{}).Select("group_id").Where("channel_id = ?", channelID)
		var groups []Group
		if err := tx.Preload("Routes", func(db *gorm.DB) *gorm.DB { return db.Order("priority, id") }).Where("id IN (?)", related).Order("id").Find(&groups).Error; err != nil {
			return err
		}
		if len(groups) != len(expected) {
			return errChannelRouteOrderChanged
		}
		if len(groups) == 0 {
			return gorm.ErrRecordNotFound
		}
		for _, group := range groups {
			preview, exists := expected[group.ID]
			if !exists || preview.Revision != groupEditRevision(group) || (group.Strategy != "priority" && group.Strategy != "weighted" && group.Strategy != "manual") {
				return errChannelRouteOrderChanged
			}
			var actualIDs []uint
			for _, route := range group.Routes {
				if route.ChannelID == channelID {
					actualIDs = append(actualIDs, route.ID)
				}
			}
			if !sameUintIDs(actualIDs, preview.ChannelRouteIDs) {
				return errChannelRouteOrderChanged
			}
		}

		channelAvailable := false
		if input.SelectManual {
			var count int64
			if err := enabledChannels(tx).Model(&Channel{}).Where("channels.id = ?", channelID).Count(&count).Error; err != nil {
				return err
			}
			channelAvailable = count > 0
		}
		result.ModelCount = len(groups)
		for _, group := range groups {
			ordered, moved := moveChannelRoutes(group.Routes, channelID, input.Direction)
			if moved > 0 {
				if err := saveRouteOrder(tx, group, ordered); err != nil {
					return err
				}
				result.ReorderedModels++
				result.MovedRoutes += moved
				changedGroups[group.ID] = true
				for _, routeID := range ordered {
					changedRouteIDs[routeID] = true
				}
			}
			if !input.SelectManual || group.Strategy != "manual" {
				continue
			}
			if !channelAvailable {
				result.UnavailableManualModels++
				continue
			}
			if slices.ContainsFunc(group.Routes, func(route Route) bool {
				return route.ID == group.ActiveRouteID && route.ChannelID == channelID
			}) {
				continue
			}
			if err := tx.Model(&Group{}).Where("id = ?", group.ID).Update("active_route_id", ordered[0]).Error; err != nil {
				return err
			}
			result.SelectedModels++
			changedGroups[group.ID] = true
			for _, route := range group.Routes {
				changedRouteIDs[route.ID] = true
			}
		}
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		fail(c, 404, "该渠道没有关联模型路由")
		return
	}
	if errors.Is(err, errChannelRouteOrderChanged) {
		fail(c, 409, err.Error())
		return
	}
	if err != nil {
		fail(c, 500, "批量调整模型路由失败，原顺序和手动选择已保留")
		return
	}
	if len(changedGroups) > 0 {
		a.invalidateGatewayConfig()
		a.mu.Lock()
		for groupID := range changedGroups {
			delete(a.groupRouting, groupID)
		}
		for routeID := range changedRouteIDs {
			delete(a.weights, routeID)
		}
		a.mu.Unlock()
	}
	c.JSON(200, result)
}

func sameUintIDs(left, right []uint) bool {
	if len(left) != len(right) {
		return false
	}
	leftCopy, rightCopy := slices.Clone(left), slices.Clone(right)
	slices.Sort(leftCopy)
	slices.Sort(rightCopy)
	return slices.Equal(leftCopy, rightCopy)
}
