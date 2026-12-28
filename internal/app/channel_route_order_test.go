package app

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func channelRouteOrderFixture(t *testing.T, a *App, strategy, name string, target *Channel) Group {
	t.Helper()
	channels := []*Channel{}
	for index := range 4 {
		channel := &Channel{Name: fmt.Sprintf("%s-channel-%d", name, index), Enabled: true}
		if index == 1 || index == 3 {
			channel = target
		}
		if channel.ID == 0 {
			if err := a.DB.Create(channel).Error; err != nil {
				t.Fatal(err)
			}
		}
		channels = append(channels, channel)
	}
	group := Group{Name: name, Strategy: strategy, Routes: []Route{
		{ChannelID: channels[0].ID, Model: "other-first", Weight: 9, Priority: 0},
		{ChannelID: channels[1].ID, Model: "target-first", Weight: 7, Priority: 1},
		{ChannelID: channels[2].ID, Model: "other-second", Weight: 5, Priority: 2},
		{ChannelID: channels[3].ID, Model: "target-second", Weight: 3, Priority: 3},
	}}
	if err := a.DB.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	return group
}

func channelRouteOrderBody(t *testing.T, a *App, channelID uint, direction string, selectManual bool) object {
	t.Helper()
	var groups []Group
	if err := a.DB.Preload("Routes", func(tx *gorm.DB) *gorm.DB { return tx.Order("priority, id") }).Order("id").Find(&groups).Error; err != nil {
		t.Fatal(err)
	}
	expected := []expectedChannelRouteGroup{}
	for _, group := range groups {
		ids := []uint{}
		for _, route := range group.Routes {
			if route.ChannelID == channelID {
				ids = append(ids, route.ID)
			}
		}
		if len(ids) > 0 {
			expected = append(expected, expectedChannelRouteGroup{ID: group.ID, Revision: groupEditRevision(group), ChannelRouteIDs: ids})
		}
	}
	return object{"direction": direction, "select_manual": selectManual, "expected_groups": expected}
}

func assertChannelOrder(t *testing.T, a *App, groupID uint, wantChannelIDs []uint) Group {
	t.Helper()
	group := loadOrderedGroup(t, a, groupID)
	got := make([]uint, len(group.Routes))
	for index, route := range group.Routes {
		got[index] = route.ChannelID
	}
	if !reflect.DeepEqual(got, wantChannelIDs) {
		t.Fatalf("channel order %v, want %v", got, wantChannelIDs)
	}
	return group
}

func TestChannelRouteOrderMovesEveryMatchingRouteAcrossStrategies(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	target := &Channel{Name: "target", Enabled: true}
	if err := a.DB.Create(target).Error; err != nil {
		t.Fatal(err)
	}
	unrelated := routeOrderGroupForTest(t, a, "priority", "unrelated")
	unrelated = loadOrderedGroup(t, a, unrelated.ID)
	var groups []Group
	for _, strategy := range []string{"priority", "weighted", "manual"} {
		group := channelRouteOrderFixture(t, a, strategy, strategy, target)
		if strategy == "manual" {
			group.ActiveRouteID = group.Routes[0].ID
			if err := a.DB.Model(&group).Update("active_route_id", group.ActiveRouteID).Error; err != nil {
				t.Fatal(err)
			}
		}
		groups = append(groups, group)
	}
	path := fmt.Sprintf("/api/channels/%d/routes/order", target.ID)
	for _, order := range []struct {
		direction string
		indexes   []int
	}{
		{direction: "top", indexes: []int{1, 3, 0, 2}},
		{direction: "bottom", indexes: []int{0, 2, 1, 3}},
	} {
		body := channelRouteOrderBody(t, a, target.ID, order.direction, false)
		response := call(h, "PATCH", path, jsonString(body), cookie)
		if response.Code != 200 || !strings.Contains(response.Body.String(), `"reordered_models":3`) {
			t.Fatalf("%s failed: %d %s", order.direction, response.Code, response.Body.String())
		}
		for _, group := range groups {
			saved := loadOrderedGroup(t, a, group.ID)
			if saved.Strategy != group.Strategy || saved.ActiveRouteID != group.ActiveRouteID {
				t.Fatalf("%s changed strategy or manual selection", group.Name)
			}
			for index, original := range order.indexes {
				route, old := saved.Routes[index], group.Routes[original]
				weight := old.Weight
				if group.Strategy == "weighted" {
					weight = len(order.indexes) - index
				}
				if route.ID != old.ID || route.Priority != index || route.Weight != weight {
					t.Fatalf("%s %s route %d: got ID %d, priority %d, weight %d; want ID %d, priority %d, weight %d",
						order.direction, group.Name, index, route.ID, route.Priority, route.Weight, old.ID, index, weight)
				}
			}
		}
	}
	if after := loadOrderedGroup(t, a, unrelated.ID); !reflect.DeepEqual(unrelated, after) {
		t.Fatal("ordering changed an unrelated model")
	}
}

func TestChannelRouteOrderBottomPreservesRelativeOrderAndIsIdempotent(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	target := &Channel{Name: "target", Enabled: true}
	if err := a.DB.Create(target).Error; err != nil {
		t.Fatal(err)
	}
	group := channelRouteOrderFixture(t, a, "weighted", "model", target)
	body := channelRouteOrderBody(t, a, target.ID, "bottom", false)
	path := fmt.Sprintf("/api/channels/%d/routes/order", target.ID)
	if response := call(h, "PATCH", path, jsonString(body), cookie); response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	saved := assertChannelOrder(t, a, group.ID, []uint{group.Routes[0].ChannelID, group.Routes[2].ChannelID, target.ID, target.ID})
	if saved.Routes[0].Weight != 4 || saved.Routes[3].Weight != 1 {
		t.Fatal("weighted route order did not recalculate from top to bottom")
	}
	if err := a.DB.Model(&Route{}).Where("id = ?", saved.Routes[0].ID).Update("weight", 42).Error; err != nil {
		t.Fatal(err)
	}
	body = channelRouteOrderBody(t, a, target.ID, "bottom", false)
	if response := call(h, "PATCH", path, jsonString(body), cookie); response.Code != 200 || !strings.Contains(response.Body.String(), `"reordered_models":0`) {
		t.Fatal(response.Code, response.Body.String())
	}
	saved = loadOrderedGroup(t, a, group.ID)
	if saved.Routes[0].Weight != 42 || saved.Routes[3].Weight != 1 {
		t.Fatal("idempotent ordering changed custom weights")
	}
	if response := call(h, "PATCH", path, jsonString(channelRouteOrderBody(t, a, target.ID, "top", false)), cookie); response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	saved = assertChannelOrder(t, a, group.ID, []uint{target.ID, target.ID, group.Routes[0].ChannelID, group.Routes[2].ChannelID})
	for index, route := range saved.Routes {
		if route.Priority != index || route.Weight != 4-index {
			t.Fatalf("route %d did not retain the expected weighted order", route.ID)
		}
	}
}

func TestChannelRouteOrderCanSelectManualRouteWithoutMovingAndSkipsUnavailable(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	target := &Channel{Name: "target", Enabled: true}
	if err := a.DB.Create(target).Error; err != nil {
		t.Fatal(err)
	}
	group := channelRouteOrderFixture(t, a, "manual", "model", target)
	preordered := []Route{group.Routes[1], group.Routes[3], group.Routes[0], group.Routes[2]}
	for index, route := range preordered {
		if err := a.DB.Model(&Route{}).Where("id = ?", route.ID).Update("priority", index).Error; err != nil {
			t.Fatal(err)
		}
	}
	active := group.Routes[0].ID
	if err := a.DB.Model(&Group{}).Where("id = ?", group.ID).Update("active_route_id", active).Error; err != nil {
		t.Fatal(err)
	}
	body := channelRouteOrderBody(t, a, target.ID, "top", true)
	response := call(h, "PATCH", fmt.Sprintf("/api/channels/%d/routes/order", target.ID), jsonString(body), cookie)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"selected_models":1`) || !strings.Contains(response.Body.String(), `"reordered_models":0`) {
		t.Fatalf("top-position manual selection failed: %d %s", response.Code, response.Body.String())
	}
	saved := loadOrderedGroup(t, a, group.ID)
	if saved.ActiveRouteID != group.Routes[1].ID {
		t.Fatal("manual selection did not choose the first matching route in stable order")
	}
	if err := a.DB.Model(&Group{}).Where("id = ?", group.ID).Update("active_route_id", group.Routes[3].ID).Error; err != nil {
		t.Fatal(err)
	}
	body = channelRouteOrderBody(t, a, target.ID, "top", true)
	response = call(h, "PATCH", fmt.Sprintf("/api/channels/%d/routes/order", target.ID), jsonString(body), cookie)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"selected_models":0`) {
		t.Fatalf("already-selected matching route was changed: %d %s", response.Code, response.Body.String())
	}
	saved = loadOrderedGroup(t, a, group.ID)
	if saved.ActiveRouteID != group.Routes[3].ID {
		t.Fatal("an existing valid manual selection was changed")
	}
	if err := a.DB.Model(target).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Model(&Group{}).Where("id = ?", group.ID).Update("active_route_id", group.Routes[0].ID).Error; err != nil {
		t.Fatal(err)
	}
	body = channelRouteOrderBody(t, a, target.ID, "bottom", true)
	if response := call(h, "PATCH", fmt.Sprintf("/api/channels/%d/routes/order", target.ID), jsonString(body), cookie); response.Code != 400 {
		t.Fatalf("manual selection was accepted for a bottom operation: %d", response.Code)
	}
	body = channelRouteOrderBody(t, a, target.ID, "top", true)
	response = call(h, "PATCH", fmt.Sprintf("/api/channels/%d/routes/order", target.ID), jsonString(body), cookie)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"unavailable_manual_models":1`) {
		t.Fatalf("unavailable channel was not reported: %d %s", response.Code, response.Body.String())
	}
	saved = loadOrderedGroup(t, a, group.ID)
	if saved.ActiveRouteID != group.Routes[0].ID {
		t.Fatal("unavailable channel replaced the active manual route")
	}
}

func TestChannelRouteOrderConflictAndTransactionRollback(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	target := &Channel{Name: "target", Enabled: true}
	if err := a.DB.Create(target).Error; err != nil {
		t.Fatal(err)
	}
	first := channelRouteOrderFixture(t, a, "manual", "model-first", target)
	group := channelRouteOrderFixture(t, a, "manual", "model-second", target)
	path := fmt.Sprintf("/api/channels/%d/routes/order", target.ID)
	for _, change := range []struct {
		where  *gorm.DB
		column string
		value  any
	}{
		{a.DB.Model(&Route{}).Where("id = ?", group.Routes[0].ID), "weight", 12},
		{a.DB.Model(&Route{}).Where("id = ?", group.Routes[0].ID), "priority", 10},
		{a.DB.Model(&Route{}).Where("id = ?", group.Routes[0].ID), "model", "changed-upstream-model"},
		{a.DB.Model(&group), "active_route_id", group.Routes[0].ID},
		{a.DB.Model(&first), "strategy", "weighted"},
	} {
		body := channelRouteOrderBody(t, a, target.ID, "top", true)
		if err := change.where.Update(change.column, change.value).Error; err != nil {
			t.Fatal(err)
		}
		if response := call(h, "PATCH", path, jsonString(body), cookie); response.Code != 409 || !strings.Contains(response.Body.String(), "刷新") {
			t.Fatalf("stale %s accepted: %d %s", change.column, response.Code, response.Body.String())
		}
	}
	body := channelRouteOrderBody(t, a, target.ID, "top", true)
	trigger := fmt.Sprintf("CREATE TRIGGER reject_channel_order BEFORE UPDATE ON groups WHEN OLD.id = %d BEGIN SELECT RAISE(ABORT, 'forced failure'); END", group.ID)
	if err := a.DB.Exec(trigger).Error; err != nil {
		t.Fatal(err)
	}
	before := loadOrderedGroup(t, a, group.ID)
	beforeFirst := loadOrderedGroup(t, a, first.ID)
	a.weights[group.Routes[0].ID] = 33
	a.groupRouting = map[uint]*groupRouteState{group.ID: {Current: group.Routes[0].ID}}
	if response := call(h, "PATCH", path, jsonString(body), cookie); response.Code != 500 {
		t.Fatalf("forced transaction failure did not fail: %d %s", response.Code, response.Body.String())
	}
	if after := loadOrderedGroup(t, a, group.ID); !reflect.DeepEqual(before, after) {
		t.Fatal("failed order and selection transaction was not rolled back")
	}
	if after := loadOrderedGroup(t, a, first.ID); !reflect.DeepEqual(beforeFirst, after) {
		t.Fatal("failure did not roll back sorting on the earlier model")
	}
	if a.weights[group.Routes[0].ID] != 33 || a.groupRouting[group.ID] == nil {
		t.Fatal("failed transaction invalidated scheduling state")
	}
}

func TestChannelRouteOrderRejectsChangedModelSet(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	target := Channel{Name: "target", Enabled: true}
	if err := a.DB.Create(&target).Error; err != nil {
		t.Fatal(err)
	}
	channelRouteOrderFixture(t, a, "manual", "first", &target)
	body := channelRouteOrderBody(t, a, target.ID, "top", false)
	path := fmt.Sprintf("/api/channels/%d/routes/order", target.ID)
	channelRouteOrderFixture(t, a, "priority", "added", &target)
	if response := call(h, "PATCH", path, jsonString(body), cookie); response.Code != 409 {
		t.Fatalf("new model absent from preview accepted: %d %s", response.Code, response.Body.String())
	}
	body = channelRouteOrderBody(t, a, target.ID, "top", false)
	if err := a.DB.Where("channel_id = ?", target.ID).Delete(&Route{}).Error; err != nil {
		t.Fatal(err)
	}
	if response := call(h, "PATCH", path, jsonString(body), cookie); response.Code != 409 {
		t.Fatalf("preview accepted after all associations disappeared: %d %s", response.Code, response.Body.String())
	}
}

func TestChannelRouteOrderRejectsChannelWithoutAssociatedModels(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	channel := Channel{Name: "unrouted", Enabled: true}
	if err := a.DB.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	response := call(h, "PATCH", fmt.Sprintf("/api/channels/%d/routes/order", channel.ID), jsonString(object{
		"direction": "top", "expected_groups": []expectedChannelRouteGroup{},
	}), cookie)
	if response.Code != 404 || !strings.Contains(response.Body.String(), "没有关联") {
		t.Fatalf("unrelated channel did not return a clear no-model result: %d %s", response.Code, response.Body.String())
	}
}

func TestChannelRouteOrderRefreshesRelatedCacheAndPreservesUnrelatedState(t *testing.T) {
	a := testApp(t)
	h := a.Router()
	cookie := loginForTest(t, h)
	target := &Channel{Name: "target", Enabled: true}
	if err := a.DB.Create(target).Error; err != nil {
		t.Fatal(err)
	}
	group := channelRouteOrderFixture(t, a, "priority", "model", target)
	other := routeOrderGroupForTest(t, a, "priority", "other")
	a.weights[group.Routes[0].ID], a.weights[other.Routes[0].ID] = 11, 22
	a.groupRouting = map[uint]*groupRouteState{
		group.ID: {Current: group.Routes[0].ID},
		other.ID: {Current: other.Routes[0].ID},
	}
	if _, err := a.gatewayGroupByName(a.DB, group.Name); err != nil {
		t.Fatal(err)
	}
	cache := a.gatewayCache()
	cache.mu.RLock()
	generation := cache.generation
	cache.mu.RUnlock()
	body := channelRouteOrderBody(t, a, target.ID, "top", false)
	if response := call(h, "PATCH", fmt.Sprintf("/api/channels/%d/routes/order", target.ID), jsonString(body), cookie); response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	cache.mu.RLock()
	newGeneration := cache.generation
	_, cached := cache.groupsByName[group.Name]
	cache.mu.RUnlock()
	if newGeneration <= generation || cached {
		t.Fatal("successful batch reorder did not invalidate gateway configuration")
	}
	fresh, err := a.gatewayGroupByName(a.DB, group.Name)
	if err != nil || !slices.ContainsFunc(fresh.Routes, func(route Route) bool {
		return route.ID == group.Routes[1].ID && route.Priority == 0
	}) {
		t.Fatalf("gateway did not reload the new order: %v, %v", fresh.Routes, err)
	}
	if a.groupRouting[group.ID] != nil || a.groupRouting[other.ID] == nil || a.weights[group.Routes[0].ID] != 0 || a.weights[other.Routes[0].ID] != 22 {
		t.Fatal("batch reorder did not limit scheduling invalidation to affected models")
	}
}
