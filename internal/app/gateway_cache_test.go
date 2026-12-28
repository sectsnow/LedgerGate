package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type gatewayCacheFixture struct {
	a        *App
	h        http.Handler
	token    string
	cookie   string
	group    Group
	channels []Channel
	calls    []atomic.Int32
}

func newGatewayCacheFixture(t *testing.T, linkedAccount bool, channelCount int) gatewayCacheFixture {
	t.Helper()
	a := testApp(t)
	servers := make([]*httptest.Server, channelCount)
	fixture := gatewayCacheFixture{a: a, calls: make([]atomic.Int32, channelCount)}
	var accountID *uint
	if linkedAccount {
		account := Account{Name: "cache-account", Enabled: true}
		if err := a.DB.Create(&account).Error; err != nil {
			t.Fatal(err)
		}
		accountID = &account.ID
	}
	for index := range channelCount {
		calls := &fixture.calls[index]
		servers[index] = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			chatResponse(w)
		}))
		t.Cleanup(servers[index].Close)
		channel := Channel{
			Name: fmt.Sprintf("cache-channel-%d", index), AccountID: accountID, Enabled: true,
			BaseURL: servers[index].URL, APIKey: a.seal("cache-upstream-key"), Protocol: "openai",
			Protocols: []string{"openai"}, TimeoutSeconds: 2, CooldownSeconds: 60,
		}
		if err := a.DB.Create(&channel).Error; err != nil {
			t.Fatal(err)
		}
		fixture.channels = append(fixture.channels, channel)
	}
	fixture.group = Group{Name: "cache-model", Strategy: "priority"}
	if err := a.DB.Create(&fixture.group).Error; err != nil {
		t.Fatal(err)
	}
	for index, channel := range fixture.channels {
		route := Route{GroupID: fixture.group.ID, ChannelID: channel.ID, Model: "upstream-model", Weight: 1, Priority: index}
		if err := a.DB.Create(&route).Error; err != nil {
			t.Fatal(err)
		}
	}
	fixture.h = a.Router()
	fixture.cookie = loginForTest(t, fixture.h)
	response := call(fixture.h, http.MethodPost, "/api/keys", `{"name":"gateway cache test"}`, fixture.cookie)
	var key struct {
		Token string `json:"token"`
	}
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &key) != nil {
		t.Fatal("gateway key creation failed", response.Code, response.Body.String())
	}
	fixture.token = key.Token
	return fixture
}

func (fixture gatewayCacheFixture) request(model string) *httptest.ResponseRecorder {
	return call(fixture.h, http.MethodPost, "/v1/chat/completions", jsonString(object{
		"model": model, "messages": []any{object{"role": "user", "content": "hello"}},
	}), fixture.token)
}

func shortGatewayCacheTTL(t *testing.T) {
	t.Helper()
	previous := gatewayConfigCacheTTL
	gatewayConfigCacheTTL = 2 * time.Second
	t.Cleanup(func() { gatewayConfigCacheTTL = previous })
}

func executeGatewayCacheSQL(t *testing.T, a *App, query string, args ...any) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(a.dataDir, "ledgergate.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := sqlDB.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestGatewayConfigCacheAvoidsRepeatedQueries(t *testing.T) {
	fixture := newGatewayCacheFixture(t, true, 1)
	var loads, checks atomic.Int32
	if err := fixture.a.DB.Callback().Query().Before("gorm:query").Register("test:gateway_cache_query_count", func(db *gorm.DB) {
		if db.DryRun {
			return
		}
		switch db.Statement.Table {
		case "channels":
			if len(db.Statement.Selects) == 1 && db.Statement.Selects[0] == "id" {
				checks.Add(1)
			} else {
				loads.Add(1)
			}
		case "groups", "routes", "accounts":
			loads.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	if loads.Load() != 3 || checks.Load() != 2 {
		t.Fatalf("want 3 configuration queries and 2 enabled checks, got %d and %d", loads.Load(), checks.Load())
	}
}

func TestGatewayConfigCacheGormWritesInvalidate(t *testing.T) {
	fixture := newGatewayCacheFixture(t, false, 1)
	group, err := fixture.a.gatewayGroupByName(fixture.a.DB, fixture.group.Name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.a.gatewayGroupCandidates(fixture.a.DB, group); err != nil {
		t.Fatal(err)
	}
	cache := fixture.a.gatewayCache()
	cache.mu.RLock()
	generation := cache.generation
	cache.mu.RUnlock()
	if err := fixture.a.DB.Model(&Route{}).Where("group_id = ?", fixture.group.ID).Update("priority", 1).Error; err != nil {
		t.Fatal(err)
	}
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	if cache.generation <= generation || len(cache.groupsByID) != 0 || len(cache.channels) != 0 {
		t.Fatalf("GORM write did not invalidate gateway config: generation=%d groups=%d channels=%d", cache.generation, len(cache.groupsByID), len(cache.channels))
	}
}

func TestGatewayConfigCacheInvalidatesChannelAndAccountDisable(t *testing.T) {
	t.Run("channel", func(t *testing.T) {
		fixture := newGatewayCacheFixture(t, false, 1)
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		body := fmt.Sprintf(`{"ids":[%d],"action":"disable"}`, fixture.channels[0].ID)
		if response := call(fixture.h, http.MethodPost, "/api/channels/batch", body, fixture.cookie); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusServiceUnavailable || fixture.calls[0].Load() != 1 {
			t.Fatalf("disabled channel was forwarded: status=%d calls=%d body=%s", response.Code, fixture.calls[0].Load(), response.Body.String())
		}
	})

	t.Run("account", func(t *testing.T) {
		fixture := newGatewayCacheFixture(t, true, 1)
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		channel := fixture.channels[0]
		path := fmt.Sprintf("/api/accounts/%d/monitoring", *channel.AccountID)
		if response := call(fixture.h, http.MethodPatch, path, `{"enabled":false}`, fixture.cookie); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusServiceUnavailable || fixture.calls[0].Load() != 1 {
			t.Fatalf("paused account channel was forwarded: status=%d calls=%d body=%s", response.Code, fixture.calls[0].Load(), response.Body.String())
		}
	})
}

func TestGatewayConfigCacheInvalidatesRouteAndGroupWrites(t *testing.T) {
	t.Run("route", func(t *testing.T) {
		fixture := newGatewayCacheFixture(t, false, 2)
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		path := fmt.Sprintf("/api/groups/%d", fixture.group.ID)
		body := fmt.Sprintf(`{"name":%q,"strategy":"priority","routes":[{"channel_id":%d,"model":"upstream-model","weight":1}]}`, fixture.group.Name, fixture.channels[1].ID)
		if response := call(fixture.h, http.MethodPut, path, body, fixture.cookie); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK || fixture.calls[1].Load() != 1 || fixture.calls[0].Load() != 1 {
			t.Fatalf("route change not reflected: status=%d calls=[%d,%d] body=%s", response.Code, fixture.calls[0].Load(), fixture.calls[1].Load(), response.Body.String())
		}
	})

	t.Run("group rename", func(t *testing.T) {
		fixture := newGatewayCacheFixture(t, false, 1)
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		path := fmt.Sprintf("/api/groups/%d", fixture.group.ID)
		body := fmt.Sprintf(`{"name":"renamed-model","strategy":"priority","routes":[{"channel_id":%d,"model":"upstream-model","weight":1}]}`, fixture.channels[0].ID)
		if response := call(fixture.h, http.MethodPut, path, body, fixture.cookie); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusNotFound {
			t.Fatalf("old group name remained routable: status=%d body=%s", response.Code, response.Body.String())
		}
		if response := fixture.request("renamed-model"); response.Code != http.StatusOK || fixture.calls[0].Load() != 2 {
			t.Fatalf("new group name was not routable: status=%d calls=%d body=%s", response.Code, fixture.calls[0].Load(), response.Body.String())
		}
		if response := call(fixture.h, http.MethodDelete, path, "", fixture.cookie); response.Code != http.StatusNoContent {
			t.Fatal(response.Code, response.Body.String())
		}
		if response := fixture.request("renamed-model"); response.Code != http.StatusNotFound {
			t.Fatalf("deleted group remained routable: status=%d body=%s", response.Code, response.Body.String())
		}
	})
}

func TestGatewayConfigCacheInvalidatesDataImportAndRestoredDatabase(t *testing.T) {
	t.Run("data import", func(t *testing.T) {
		source, _ := transferFixture(t)
		raw, _ := exportTransferForTest(t, source, []string{"models"}, true)
		fixture := newGatewayCacheFixture(t, false, 1)
		if _, err := fixture.a.gatewayGroupByName(fixture.a.DB, "unified-model"); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("unexpected pre-import group: %v", err)
		}
		preview := transferPreviewForTest(t, fixture.h, fixture.cookie, raw, nil)
		response := transferUploadForTest(t, fixture.h, fixture.cookie, "/api/data-transfer/import", raw, transferTestPassword, preview.Selected, preview.Token)
		if response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		group, err := fixture.a.gatewayGroupByName(fixture.a.DB, "unified-model")
		if err != nil || len(group.Routes) != 1 {
			t.Fatalf("imported group was not visible to forwarding: group=%+v err=%v", group, err)
		}
		if response := fixture.request("unified-model"); response.Code != http.StatusServiceUnavailable {
			t.Fatalf("imported routes should start disabled: status=%d body=%s", response.Code, response.Body.String())
		}
		var channel Channel
		if err := fixture.a.DB.First(&channel, group.Routes[0].ChannelID).Error; err != nil {
			t.Fatal(err)
		}
		if channel.AccountID != nil {
			if err := fixture.a.DB.Model(&Account{}).Where("id = ?", *channel.AccountID).Update("enabled", true).Error; err != nil {
				t.Fatal(err)
			}
			fixture.a.invalidateGatewayConfig()
		}
		if err := fixture.a.DB.Model(&Channel{}).Where("id = ?", channel.ID).Updates(map[string]any{
			"enabled": true, "base_url": fixture.channels[0].BaseURL, "api_key": fixture.a.seal("imported-local-key"),
			"protocol": "openai", "protocols": jsonString([]string{"openai"}),
		}).Error; err != nil {
			t.Fatal(err)
		}
		fixture.a.invalidateGatewayConfig()
		if response := fixture.request("unified-model"); response.Code != http.StatusOK || fixture.calls[0].Load() != 1 {
			t.Fatalf("imported configuration not forwarded: status=%d calls=%d body=%s", response.Code, fixture.calls[0].Load(), response.Body.String())
		}
	})

	t.Run("restored database", func(t *testing.T) {
		fixture := newGatewayCacheFixture(t, false, 1)
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		restored := testApp(t)
		channel := fixture.channels[0]
		channel.ID, channel.APIKey = 0, restored.seal("restored-local-key")
		if err := restored.DB.Create(&channel).Error; err != nil {
			t.Fatal(err)
		}
		if err := restored.DB.Create(&APIKey{Name: "restored gateway cache test", Digest: digest(fixture.token), TokenCipher: restored.seal(fixture.token), Enabled: true}).Error; err != nil {
			t.Fatal(err)
		}
		newGroup := Group{Name: "restored-model", Strategy: "priority"}
		if err := restored.DB.Create(&newGroup).Error; err != nil {
			t.Fatal(err)
		}
		newRoute := Route{GroupID: newGroup.ID, ChannelID: channel.ID, Model: "upstream-model", Weight: 1}
		if err := restored.DB.Create(&newRoute).Error; err != nil {
			t.Fatal(err)
		}
		fixture.a.useRestoredData(restored, false)
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusNotFound {
			t.Fatalf("old group remained routable after restore: status=%d body=%s", response.Code, response.Body.String())
		}
		group, err := fixture.a.gatewayGroupByName(fixture.a.DB, "restored-model")
		if err != nil || len(group.Routes) != 1 {
			t.Fatalf("restored group was not visible to forwarding: group=%+v err=%v", group, err)
		}
		if response := fixture.request("restored-model"); response.Code != http.StatusOK || fixture.calls[0].Load() != 2 {
			t.Fatalf("restored configuration was not forwarded: status=%d calls=%d body=%s", response.Code, fixture.calls[0].Load(), response.Body.String())
		}
	})
}

func TestGatewayConfigCacheConcurrentInvalidation(t *testing.T) {
	fixture := newGatewayCacheFixture(t, false, 1)
	group, err := fixture.a.gatewayGroupByName(fixture.a.DB, fixture.group.Name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.a.gatewayGroupCandidates(fixture.a.DB, group); err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			for range 50 {
				group, err := fixture.a.gatewayGroupByName(fixture.a.DB, fixture.group.Name)
				if err == nil {
					_, _ = fixture.a.gatewayGroupCandidates(fixture.a.DB, group)
				}
			}
		})
	}
	for index := range 50 {
		if err := fixture.a.DB.Model(&Channel{}).Where("id = ?", fixture.channels[0].ID).Update("enabled", index%2 == 0).Error; err != nil {
			t.Fatal(err)
		}
		fixture.a.invalidateGatewayConfig()
	}
	workers.Wait()
	if err := fixture.a.DB.Model(&Channel{}).Where("id = ?", fixture.channels[0].ID).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	fixture.a.invalidateGatewayConfig()
	group, err = fixture.a.gatewayGroupByName(fixture.a.DB, fixture.group.Name)
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := fixture.a.gatewayGroupCandidates(fixture.a.DB, group)
	if err != nil || len(candidates) != 0 {
		t.Fatalf("disabled channel survived cache invalidation: candidates=%v err=%v", candidates, err)
	}
	if response := fixture.request(fixture.group.Name); response.Code != http.StatusServiceUnavailable || fixture.calls[0].Load() != 0 {
		t.Fatalf("disabled channel was selected after concurrent writes: status=%d calls=%d body=%s", response.Code, fixture.calls[0].Load(), response.Body.String())
	}
}

func TestGatewayConfigCacheRechecksDisabledChannelBeforeAttempt(t *testing.T) {
	fixture := newGatewayCacheFixture(t, false, 1)
	if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	checking := make(chan struct{})
	resume := make(chan struct{})
	var paused atomic.Bool
	if err := fixture.a.DB.Callback().Query().Before("gorm:query").Register("test:pause_cached_channel_recheck", func(db *gorm.DB) {
		if db.Statement.Table == "channels" && len(db.Statement.Selects) == 1 && db.Statement.Selects[0] == "id" && paused.CompareAndSwap(false, true) {
			close(checking)
			<-resume
		}
	}); err != nil {
		t.Fatal(err)
	}
	finished := make(chan *httptest.ResponseRecorder, 1)
	go func() { finished <- fixture.request(fixture.group.Name) }()
	select {
	case <-checking:
	case response := <-finished:
		close(resume)
		t.Fatal("cached request skipped the enabled check", response.Code, response.Body.String())
	case <-time.After(5 * time.Second):
		close(resume)
		t.Fatal("request did not reach the enabled check")
	}
	body := fmt.Sprintf(`{"ids":[%d],"action":"disable"}`, fixture.channels[0].ID)
	response := call(fixture.h, http.MethodPost, "/api/channels/batch", body, fixture.cookie)
	close(resume)
	forwarded := <-finished
	if response.Code != http.StatusOK || forwarded.Code != http.StatusServiceUnavailable || fixture.calls[0].Load() != 1 {
		t.Fatalf("stale candidate reached upstream: disable=%s status=%d calls=%d body=%s", response.Body.String(), forwarded.Code, fixture.calls[0].Load(), forwarded.Body.String())
	}
}

func TestGatewayConfigCacheExpiresAfterDirectChannelDisable(t *testing.T) {
	shortGatewayCacheTTL(t)
	fixture := newGatewayCacheFixture(t, false, 1)
	var loads atomic.Int32
	if err := fixture.a.DB.Callback().Query().Before("gorm:query").Register("test:gateway_cache_direct_write_query_count", func(db *gorm.DB) {
		if db.DryRun {
			return
		}
		switch db.Statement.Table {
		case "groups", "routes", "accounts":
			loads.Add(1)
		case "channels":
			if len(db.Statement.Selects) != 1 || db.Statement.Selects[0] != "id" {
				loads.Add(1)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	group, err := fixture.a.gatewayGroupByName(fixture.a.DB, fixture.group.Name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.a.gatewayGroupCandidates(fixture.a.DB, group); err != nil {
		t.Fatal(err)
	}
	loads.Store(0)
	executeGatewayCacheSQL(t, fixture.a, "UPDATE channels SET enabled = 0 WHERE id = ?", fixture.channels[0].ID)
	group, err = fixture.a.gatewayGroupByName(fixture.a.DB, fixture.group.Name)
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := fixture.a.gatewayGroupCandidates(fixture.a.DB, group)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("cache should remain hot before expiry: candidates=%d err=%v", len(candidates), err)
	}
	if loads.Load() != 0 {
		t.Fatalf("cache hit issued %d configuration queries before expiry", loads.Load())
	}
	time.Sleep(gatewayConfigCacheTTL + 10*time.Millisecond)
	if response := fixture.request(fixture.group.Name); response.Code != http.StatusServiceUnavailable || fixture.calls[0].Load() != 0 {
		t.Fatalf("expired cache still selected disabled channel: status=%d calls=%d body=%s", response.Code, fixture.calls[0].Load(), response.Body.String())
	}
	if loads.Load() == 0 {
		t.Fatal("expired cache did not reload configuration")
	}
}

func TestGatewayConfigCacheExpiresAfterDirectRouteAndGroupWrites(t *testing.T) {
	t.Run("route change", func(t *testing.T) {
		shortGatewayCacheTTL(t)
		fixture := newGatewayCacheFixture(t, false, 2)
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		executeGatewayCacheSQL(t, fixture.a, "UPDATE routes SET channel_id = ? WHERE group_id = ?", fixture.channels[1].ID, fixture.group.ID)
		time.Sleep(gatewayConfigCacheTTL + 10*time.Millisecond)
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK || fixture.calls[0].Load() != 1 || fixture.calls[1].Load() != 1 {
			t.Fatalf("expired cache did not apply direct route change: status=%d calls=[%d,%d] body=%s", response.Code, fixture.calls[0].Load(), fixture.calls[1].Load(), response.Body.String())
		}
	})

	t.Run("group delete", func(t *testing.T) {
		shortGatewayCacheTTL(t)
		fixture := newGatewayCacheFixture(t, false, 1)
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
		executeGatewayCacheSQL(t, fixture.a, "DELETE FROM groups WHERE id = ?", fixture.group.ID)
		time.Sleep(gatewayConfigCacheTTL + 10*time.Millisecond)
		if response := fixture.request(fixture.group.Name); response.Code != http.StatusNotFound {
			t.Fatalf("expired cache kept deleted group routable: status=%d body=%s", response.Code, response.Body.String())
		}
	})
}

func TestGatewayConfigCacheRecheckFailureInvalidatesStaleCache(t *testing.T) {
	fixture := newGatewayCacheFixture(t, false, 1)
	updateRuntimeSettingForTest(t, fixture.a, object{"request_timeout_seconds": 1})
	if response := fixture.request(fixture.group.Name); response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	checking := make(chan struct{})
	resume := make(chan struct{})
	var paused atomic.Bool
	if err := fixture.a.DB.Callback().Query().Before("gorm:query").Register("test:pause_stale_channel_recheck", func(db *gorm.DB) {
		if db.Statement.Table == "channels" && len(db.Statement.Selects) == 1 && db.Statement.Selects[0] == "id" && paused.CompareAndSwap(false, true) {
			close(checking)
			<-resume
		}
	}); err != nil {
		t.Fatal(err)
	}
	finished := make(chan *httptest.ResponseRecorder, 1)
	go func() { finished <- fixture.request(fixture.group.Name) }()
	select {
	case <-checking:
	case response := <-finished:
		close(resume)
		t.Fatal("request skipped the enabled check", response.Code, response.Body.String())
	case <-time.After(5 * time.Second):
		close(resume)
		t.Fatal("request did not reach the enabled check")
	}
	executeGatewayCacheSQL(t, fixture.a, "UPDATE channels SET enabled = 0 WHERE id = ?", fixture.channels[0].ID)
	fixture.a.mu.Lock()
	fixture.a.health[fixture.channels[0].ID] = channelState{Until: time.Now().Add(5 * time.Second), Status: http.StatusBadGateway}
	fixture.a.mu.Unlock()
	close(resume)
	select {
	case response := <-finished:
		if response.Code != http.StatusServiceUnavailable || fixture.calls[0].Load() != 1 {
			t.Fatalf("stale-cache recheck did not converge: status=%d calls=%d body=%s", response.Code, fixture.calls[0].Load(), response.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stale-cache recheck did not finish")
	}
}
