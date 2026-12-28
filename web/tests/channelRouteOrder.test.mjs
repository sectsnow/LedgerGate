import assert from "node:assert/strict";
import test from "node:test";
import { expectedChannelRouteGroups, previewChannelRouteOrder } from "../src/channelRouteOrder.ts";

const group = (id, strategy, active, routes) => ({
  id,
  strategy,
  active_route_id: active,
  route_revision: `revision-${id}`,
  routes: routes.map(([routeID, channelID]) => ({ id: routeID, channel_id: channelID })),
});

test("preview counts cross-model stable moves and target-position groups", () => {
  const groups = [
    group(1, "priority", 0, [[11, 2], [12, 1], [13, 2], [14, 1]]),
    group(2, "weighted", 0, [[21, 1], [23, 2], [22, 1]]),
    group(3, "manual", 31, [[31, 1], [32, 2]]),
  ];
  const preview = previewChannelRouteOrder(groups, 1, "top");

  assert.equal(preview.modelCount, 3);
  assert.equal(preview.reorderedModels, 2);
  assert.equal(preview.unchangedModels, 1);
  assert.equal(preview.movedRoutes, 6);
  assert.equal(preview.priorityModels, 1);
  assert.equal(preview.weightedModels, 1);
  assert.equal(preview.manualModels, 1);
  assert.equal(preview.reorderedManualModels, 0);
  assert.equal(preview.selectedManualModels, 1);
  assert.deepEqual(expectedChannelRouteGroups(preview.groups, 1), [
    { id: 1, route_revision: "revision-1", channel_route_ids: [12, 14] },
    { id: 2, route_revision: "revision-2", channel_route_ids: [21, 22] },
    { id: 3, route_revision: "revision-3", channel_route_ids: [31] },
  ]);
});

test("a manual route already at the top can still need selection", () => {
  const preview = previewChannelRouteOrder([
    group(1, "manual", 12, [[11, 1], [12, 2]]),
    group(2, "manual", 21, [[21, 2]]),
  ], 1, "top");

  assert.equal(preview.modelCount, 1);
  assert.equal(preview.reorderedModels, 0);
  assert.equal(preview.manualModels, 1);
  assert.equal(preview.selectedManualModels, 0);
});

test("bottom preview moves all matching routes while retaining target route order", () => {
  const preview = previewChannelRouteOrder([
    group(1, "priority", 0, [[11, 1], [12, 2], [13, 1], [14, 2]]),
  ], 1, "bottom");

  assert.equal(preview.reorderedModels, 1);
  assert.equal(preview.movedRoutes, 4);
  assert.equal(preview.unchangedModels, 0);
});
