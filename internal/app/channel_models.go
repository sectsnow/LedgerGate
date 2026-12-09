package app

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"gorm.io/gorm"
)

func normalizeChannelModels(models []string) ([]string, error) {
	if len(models) > 10000 {
		return nil, errors.New("每条渠道最多保存 10000 个模型")
	}
	result := []string{}
	seen := map[string]bool{}
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" || len(model) > 150 || strings.IndexFunc(model, unicode.IsControl) >= 0 {
			return nil, errors.New("模型名称须为 1–150 字节，且不能包含控制字符")
		}
		if !seen[model] {
			seen[model] = true
			result = append(result, model)
		}
	}
	return result, nil
}

func readChannelModels(raw string) ([]string, error) {
	var models []string
	if json.Unmarshal([]byte(raw), &models) != nil || models == nil {
		return nil, errors.New("已保存的渠道模型列表格式无效，请编辑后重试")
	}
	return normalizeChannelModels(models)
}

func removedChannelModels(previous string, models []string) []string {
	saved, err := readChannelModels(previous)
	if err != nil {
		// 旧清单格式无效时仍可重新保存。
		return nil
	}
	kept := make(map[string]bool, len(models))
	for _, model := range models {
		kept[model] = true
	}
	var removed []string
	for _, model := range saved {
		if !kept[model] {
			removed = append(removed, model)
		}
	}
	return removed
}

func deleteChannelModelRoutes(tx *gorm.DB, channelID uint, models []string) ([]uint, error) {
	if len(models) == 0 {
		return nil, nil
	}
	matching := tx.Where("channel_id = ? AND model IN ?", channelID, models).Session(&gorm.Session{})
	var ids []uint
	if err := matching.Model(&Route{}).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		return nil, err
	}
	if err := tx.Model(&Group{}).Where("active_route_id IN (?)", matching.Model(&Route{}).Select("id")).Update("active_route_id", 0).Error; err != nil {
		return nil, err
	}
	return ids, matching.Delete(&Route{}).Error
}
