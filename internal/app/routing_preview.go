package app

import (
	"net/netip"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type previewMember struct {
	RouteID  uint   `json:"route_id"`
	Channel  string `json:"channel"`
	Model    string `json:"model"`
	Protocol string `json:"protocol"`
	Reason   string `json:"reason"`
}

// 在独立副本上运行实际调度器，避免推进权重、切换亲和成员或占用探测。
func (a *App) previewScheduler(group Group) *App {
	a.mu.Lock()
	defer a.mu.Unlock()
	sim := &App{weights: map[uint]int{}, health: map[uint]channelState{}, routeHealth: map[uint]channelState{}, groupRouting: map[uint]*groupRouteState{}}
	for _, r := range group.Routes {
		sim.weights[r.ID] = a.weights[r.ID]
		sim.health[r.ChannelID] = a.health[r.ChannelID]
		sim.routeHealth[r.ID] = a.routeHealth[r.ID]
	}
	if state := a.groupRouting[group.ID]; state != nil {
		snapshot := *state
		sim.groupRouting[group.ID] = &snapshot
	}
	return sim
}

func (a *App) previewKeyReason(c *gin.Context, key APIKey, model, ip string) string {
	switch {
	case !key.Enabled:
		return "密钥已停用"
	case key.ExpiresAt != nil && !key.ExpiresAt.After(time.Now()):
		return "密钥已到期"
	}
	if _, reason := a.keyIPFailure(ip, key); reason != "" {
		return reason
	}
	if key.BudgetMicros != nil && key.UsedMicros >= *key.BudgetMicros {
		return "网关密钥已达到消费上限"
	}
	if _, reason, _ := a.keyLimit(c.Request.Context(), key, false); reason != "" {
		return reason
	}
	if len(key.AllowedModels) > 0 && !slices.Contains(key.AllowedModels, model) {
		return "此密钥不允许使用该模型"
	}
	return ""
}

func (a *App) routingPreview(c *gin.Context) {
	var input struct {
		GroupID  uint   `json:"group_id"`
		KeyID    uint   `json:"key_id"`
		Protocol string `json:"protocol"`
		ClientIP string `json:"client_ip"`
	}
	if c.ShouldBindJSON(&input) != nil || input.GroupID == 0 || !validProtocol(input.Protocol) {
		fail(c, 400, "请指定模型和有效协议")
		return
	}
	if input.ClientIP == "" {
		input.ClientIP = requestClientIP(c)
	} else if ip, err := netip.ParseAddr(input.ClientIP); err != nil || ip.Zone() != "" {
		fail(c, 400, "模拟来源 IP 无效")
		return
	}
	db := a.DB.WithContext(c.Request.Context())
	var group Group
	if err := db.Preload("Routes").First(&group, input.GroupID).Error; err != nil {
		fail(c, 404, "无法读取模型路由")
		return
	}
	if input.KeyID != 0 {
		var key APIKey
		if db.First(&key, input.KeyID).Error != nil {
			fail(c, 404, "无法读取网关密钥")
			return
		}
		if reason := a.previewKeyReason(c, key, group.Name, input.ClientIP); reason != "" {
			c.JSON(200, object{"reason": reason, "selected": 0, "members": []previewMember{}, "client_ip": input.ClientIP})
			return
		}
	}
	ids := make([]uint, 0, len(group.Routes))
	for _, r := range group.Routes {
		ids = append(ids, r.ChannelID)
	}
	var rows []Channel
	if err := db.Select("id", "name", "account_id", "protocol", "protocols", "enabled", "auto_disabled_reason").Preload("Account", func(tx *gorm.DB) *gorm.DB {
		return tx.Select("id", "enabled", "status", "checked_at", "interval_seconds", "block_empty", "balance")
	}).Where("id IN ?", ids).Find(&rows).Error; err != nil {
		fail(c, 500, "读取渠道失败")
		return
	}
	channels := map[uint]Channel{}
	for _, ch := range rows {
		channels[ch.ID] = ch
	}
	sim := a.previewScheduler(group)
	body := object{"model": group.Name}
	if input.Protocol == "responses" {
		body["input"] = "preview"
	} else {
		body["messages"] = []any{object{"role": "user", "content": "preview"}}
		if input.Protocol == "anthropic" {
			body["max_tokens"] = 1
		}
	}
	prepared := map[string]preparedProtocol{}
	members := make([]previewMember, 0, len(group.Routes))
	available := []candidate{}
	now := time.Now()
	for _, r := range group.Routes {
		ch := channels[r.ChannelID]
		row := previewMember{RouteID: r.ID, Model: r.Model, Channel: ch.Name}
		switch {
		case !ch.Enabled && ch.AutoDisabledReason != "":
			row.Reason = "渠道已自动停用"
		case !ch.Enabled:
			row.Reason = "渠道已停用或不存在"
		case ch.AccountID != nil && (ch.Account == nil || !ch.Account.Enabled):
			row.Reason = "账户已暂停或不存在"
		case blockedOnBalance(ch.Account, now):
			row.Reason = "账户余额已耗尽"
		case group.Strategy == "manual" && group.ActiveRouteID != r.ID:
			row.Reason = "未被手动选中"
		default:
			_, target, err := ch.prepareRequest(body, input.Protocol, prepared)
			row.Protocol = target
			if err != nil {
				row.Reason = "协议不兼容 · " + err.Error()
			} else {
				available = append(available, candidate{r, ch})
				health, route := sim.health[ch.ID], sim.routeHealth[r.ID]
				switch {
				case health.Probing || route.Probing:
					row.Reason = "正在恢复探测"
				case now.Before(health.Until):
					row.Reason = "渠道冷却中"
				case now.Before(route.Until):
					row.Reason = "模型冷却中"
				case group.Strategy == "weighted":
					row.Reason = "本轮未分配到此成员"
				default:
					row.Reason = "可用备选"
				}
			}
		}
		members = append(members, row)
	}
	selected, ok, probe := sim.pickGroup(group, available, nil, nil)
	reason := "当前没有可用路由"
	if ok {
		reason = sim.groupSelectionReason(group, selected, probe, 1, 0, "")
		for i := range members {
			if members[i].RouteID == selected.Route.ID {
				members[i].Reason = reason
			}
		}
	} else if _, waiting := sim.groupRetryAt(group, available, nil); waiting {
		reason = "当前无可用成员，实际请求将在超时前等待恢复"
	}
	c.JSON(200, object{"reason": reason, "selected": selected.Route.ID, "members": members, "client_ip": input.ClientIP})
}
