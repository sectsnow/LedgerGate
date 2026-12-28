package app

import (
	"sync"
	"time"

	"gorm.io/gorm"
)

var gatewayConfigCacheTTL = 5 * time.Second

type gatewayConfigCache struct {
	mu           sync.RWMutex
	generation   uint64
	expiresAt    time.Time
	groupsByName map[string]Group
	groupsByID   map[uint]Group
	channels     map[uint]Channel
}

func newGatewayConfigCache() *gatewayConfigCache {
	return &gatewayConfigCache{
		groupsByName: make(map[string]Group),
		groupsByID:   make(map[uint]Group),
		channels:     make(map[uint]Channel),
	}
}

func (a *App) gatewayCache() *gatewayConfigCache {
	a.gatewayConfigMu.RLock()
	cache := a.gatewayConfig
	a.gatewayConfigMu.RUnlock()
	return cache
}

func (cache *gatewayConfigCache) invalidate() {
	cache.mu.Lock()
	cache.invalidateLocked()
	cache.mu.Unlock()
}

func (cache *gatewayConfigCache) invalidateLocked() {
	cache.generation++
	cache.expiresAt = time.Time{}
	clear(cache.groupsByName)
	clear(cache.groupsByID)
	clear(cache.channels)
}

func (cache *gatewayConfigCache) expiredLocked(now time.Time) bool {
	return !cache.expiresAt.IsZero() && !now.Before(cache.expiresAt)
}

func (cache *gatewayConfigCache) expireIfNeeded() {
	cache.mu.RLock()
	expired := cache.expiredLocked(time.Now())
	cache.mu.RUnlock()
	if !expired {
		return
	}
	cache.mu.Lock()
	if cache.expiredLocked(time.Now()) {
		cache.invalidateLocked()
	}
	cache.mu.Unlock()
}

func (a *App) invalidateGatewayConfig() {
	if cache := a.gatewayCache(); cache != nil {
		cache.invalidate()
	}
}

func (a *App) registerGatewayConfigInvalidation() error {
	cache := a.gatewayCache()
	// Explicit transactions also invalidate after the outer commit.
	invalidate := func(db *gorm.DB) {
		if db.Statement == nil {
			return
		}
		table := db.Statement.Table
		if db.Statement.Schema != nil {
			table = db.Statement.Schema.Table
		}
		switch table {
		case "accounts", "channels", "groups", "routes":
			cache.invalidate()
		}
	}
	if err := a.DB.Callback().Create().After("gorm:commit_or_rollback_transaction").Register("ledgergate:invalidate_gateway_config_create", invalidate); err != nil {
		return err
	}
	if err := a.DB.Callback().Update().After("gorm:commit_or_rollback_transaction").Register("ledgergate:invalidate_gateway_config_update", invalidate); err != nil {
		return err
	}
	if err := a.DB.Callback().Delete().After("gorm:commit_or_rollback_transaction").Register("ledgergate:invalidate_gateway_config_delete", invalidate); err != nil {
		return err
	}
	return nil
}

func (a *App) gatewayGroupByName(db *gorm.DB, name string) (Group, error) {
	cache := a.gatewayCache()
	if cache == nil {
		var group Group
		err := db.Preload("Routes").Where("name = ?", name).First(&group).Error
		return group, err
	}
	cache.mu.RLock()
	expired := cache.expiredLocked(time.Now())
	group, ok := cache.groupsByName[name]
	generation := cache.generation
	cache.mu.RUnlock()
	if expired {
		cache.expireIfNeeded()
		cache.mu.RLock()
		generation = cache.generation
		cache.mu.RUnlock()
		ok = false
	}
	if ok {
		group.Routes = append([]Route(nil), group.Routes...)
		return group, nil
	}
	if err := db.Preload("Routes").Where("name = ?", name).First(&group).Error; err != nil {
		return Group{}, err
	}
	cache.mu.Lock()
	if cache.generation == generation {
		cache.expireIfNeededLocked(time.Now())
		cache.storeGroup(group)
	}
	cache.mu.Unlock()
	return group, nil
}

func (a *App) gatewayGroupByID(db *gorm.DB, id uint) (Group, error) {
	cache := a.gatewayCache()
	if cache == nil {
		var group Group
		err := db.Preload("Routes").First(&group, id).Error
		return group, err
	}
	cache.mu.RLock()
	expired := cache.expiredLocked(time.Now())
	group, ok := cache.groupsByID[id]
	generation := cache.generation
	cache.mu.RUnlock()
	if expired {
		cache.expireIfNeeded()
		cache.mu.RLock()
		generation = cache.generation
		cache.mu.RUnlock()
		ok = false
	}
	if ok {
		group.Routes = append([]Route(nil), group.Routes...)
		return group, nil
	}
	if err := db.Preload("Routes").First(&group, id).Error; err != nil {
		return Group{}, err
	}
	cache.mu.Lock()
	if cache.generation == generation {
		cache.expireIfNeededLocked(time.Now())
		cache.storeGroup(group)
	}
	cache.mu.Unlock()
	return group, nil
}

func (cache *gatewayConfigCache) storeGroup(group Group) {
	if cache.expiresAt.IsZero() {
		cache.expiresAt = time.Now().Add(gatewayConfigCacheTTL)
	}
	group.Routes = append([]Route(nil), group.Routes...)
	cache.groupsByName[group.Name] = group
	cache.groupsByID[group.ID] = group
}

func (a *App) gatewayGroupCandidates(db *gorm.DB, group Group) ([]candidate, error) {
	cache := a.gatewayCache()
	if cache == nil {
		if len(group.Routes) == 0 {
			return nil, nil
		}
		return loadGroupCandidates(db, group)
	}
	available := make(map[uint]Channel, len(group.Routes))
	var missing []uint
	var generation uint64
	for {
		cache.mu.RLock()
		if cache.expiredLocked(time.Now()) {
			cache.mu.RUnlock()
			freshGroup, err := a.gatewayGroupByID(db, group.ID)
			if err != nil {
				return nil, err
			}
			group = freshGroup
			continue
		}
		generation = cache.generation
		for _, route := range group.Routes {
			if channel, ok := cache.channels[route.ChannelID]; !ok {
				missing = append(missing, route.ChannelID)
			} else if channel.ID != 0 {
				available[channel.ID] = channel
			}
		}
		cache.mu.RUnlock()
		break
	}
	if len(group.Routes) == 0 {
		return nil, nil
	}
	if len(missing) > 0 {
		rows, err := loadEnabledChannels(db.Where("channels.id IN ?", missing))
		if err != nil {
			return nil, err
		}
		for _, channel := range rows {
			available[channel.ID] = channel
		}
		cache.mu.Lock()
		if cache.generation == generation {
			cache.expireIfNeededLocked(time.Now())
			// A zero-value entry records a channel excluded by enabledChannels.
			for _, id := range missing {
				cache.channels[id] = available[id]
			}
			if cache.expiresAt.IsZero() {
				cache.expiresAt = time.Now().Add(gatewayConfigCacheTTL)
			}
		}
		cache.mu.Unlock()
	}
	now := time.Now()
	for id, channel := range available {
		if blockedOnBalance(channel.Account, now) {
			delete(available, id)
		}
	}
	return groupCandidates(group, available), nil
}

func (cache *gatewayConfigCache) expireIfNeededLocked(now time.Time) {
	if cache.expiredLocked(now) {
		cache.invalidateLocked()
	}
}
