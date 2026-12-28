import type { Group } from "./api";

export type ChannelRouteOrderDirection = "top" | "bottom";

export type ChannelRouteOrderPreview = {
  groups: Group[];
  modelCount: number;
  reorderedModels: number;
  unchangedModels: number;
  movedRoutes: number;
  priorityModels: number;
  weightedModels: number;
  manualModels: number;
  reorderedManualModels: number;
  selectedManualModels: number;
};

export function previewChannelRouteOrder(
  groups: Group[],
  channelID: number,
  direction: ChannelRouteOrderDirection,
): ChannelRouteOrderPreview {
  const related = groups.filter((group) =>
    group.routes.some((route) => route.channel_id === channelID),
  );
  const result: ChannelRouteOrderPreview = {
    groups: related,
    modelCount: related.length,
    reorderedModels: 0,
    unchangedModels: 0,
    movedRoutes: 0,
    priorityModels: 0,
    weightedModels: 0,
    manualModels: 0,
    reorderedManualModels: 0,
    selectedManualModels: 0,
  };

  for (const group of related) {
    const matching = group.routes.filter((route) => route.channel_id === channelID);
    const other = group.routes.filter((route) => route.channel_id !== channelID);
    const ordered = direction === "top"
      ? [...matching, ...other]
      : [...other, ...matching];
    const changed = ordered.some((route, index) => route.id !== group.routes[index]?.id);
    if (!changed) {
      result.unchangedModels++;
    } else {
      result.reorderedModels++;
      result.movedRoutes += ordered.filter((route, index) => route.id !== group.routes[index]?.id).length;
      if (group.strategy === "priority") result.priorityModels++;
      if (group.strategy === "weighted") result.weightedModels++;
      if (group.strategy === "manual") result.reorderedManualModels++;
    }
    if (group.strategy === "manual") {
      result.manualModels++;
      if (group.routes.some((route) => route.id === group.active_route_id && route.channel_id === channelID)) {
        result.selectedManualModels++;
      }
    }
  }

  return result;
}

export function expectedChannelRouteGroups(groups: Group[], channelID: number) {
  return groups.map((group) => {
    const routeIDs = group.routes
      .filter((route) => route.channel_id === channelID)
      .map((route) => route.id);
    if (!group.route_revision || routeIDs.some((id) => !id)) {
      throw new Error("模型路由预览不完整，请刷新后重试。");
    }
    return {
      id: group.id,
      route_revision: group.route_revision,
      channel_route_ids: routeIDs,
    };
  });
}
