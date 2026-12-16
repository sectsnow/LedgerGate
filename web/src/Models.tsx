import { useEffect, useId, useState } from "react";
import { GripVertical, LoaderCircle, Pencil, Plus, SearchX, Trash2, Workflow } from "lucide-react";
import { api, channelEnabled, protocolNames, type AccountRow, type ChannelRow, type Data, type Group, type Route } from "./api";
import { ChannelRate } from "./Channels";
import { ChannelSelection } from "./ChannelBatch";
import { channelModelNames } from "./ChannelModelEditor";
import ModelPrice from "./ModelPrice";
import { sortRecentModelGroups, type RecentModelUsage } from "./recentModels";
import RoutingAdvice from "./RoutingAdvice";
import RoutingPreview from "./RoutingPreview";
import { GroupRoutingSummary, RouteRoutingStatus, RoutingStrategyIcon, useGroupRouting } from "./RoutingStatus";
import useRouteOrder from "./useRouteOrder";
import { Badge, Button, ConfirmDialog, Dialog, Empty, Field, SearchInput } from "./WorkspaceControls";
import { Input } from "./ui/input";
import { Select } from "./ui/select";
import { Table } from "./ui/table";
import { channelLabel, protocolsOf, strategyNames } from "./workspaceFormat";

const strategyOptions = Object.entries(strategyNames).map(([value, label]) => ({ value, label }));
const priceModeOptions = [
  { value: "auto", label: "自动同步渠道报价／公开参考价" },
  { value: "manual", label: "手动设置" },
];

export function Models({
  data,
  edit,
  run,
  refresh,
}: {
  data: Data;
  edit: (g: Group) => void;
  run: (f: () => Promise<unknown>, s?: string) => Promise<void>;
  refresh: () => Promise<void>;
}) {
  const [switching, setSwitching] = useState<number | null>(null);
  const [removing, setRemoving] = useState<number | null>(null);
  const [routeRemoval, setRouteRemoval] = useState<{ groupID: number; routeID: number; description: string; consequence: string } | null>(null);
  const [selected, setSelected] = useState(new Set<number>());
  const [deleting, setDeleting] = useState<{ groups: Group[]; all: boolean } | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteResult, setDeleteResult] = useState<{ removed: number; failed: { id: number; name: string; error: string }[]; refreshError: string } | null>(null);
  const order = useRouteOrder(refresh);
  const routing = useGroupRouting();
  const mutating = switching !== null || removing !== null || order.savingGroup !== null || deleteBusy;
  const actionsBusy = mutating || order.draggingGroup != null || deleting !== null;
  const [search, setSearch] = useState("");
  const [vendor, setVendor] = useState<string | null>("");
  const [recentUsage, setRecentUsage] = useState<RecentModelUsage[] | null>(null);
  const [recentError, setRecentError] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    api<{ items: RecentModelUsage[] }>("/request-quality?group_by=model&configured=1", "GET", undefined, controller.signal)
      .then((result) => {
        if (!controller.signal.aborted) { setRecentUsage(result.items || []); setRecentError(""); }
      })
      .catch(() => {
        if (!controller.signal.aborted) setRecentError("最近使用统计读取失败，请稍后刷新。");
      });
    return () => controller.abort();
  }, [data.groups]);
  const vendors = Array.from(new Set(data.groups.map(group => group.vendor || "其他"))).sort((a, b) => {
    if (a === "其他") return 1;
    if (b === "其他") return -1;
    return a.localeCompare(b, "zh-CN");
  });
  const query = search.trim().toLowerCase();
  const recentGroups = sortRecentModelGroups(data.groups, recentUsage || []);
  const filtered = (vendor === null ? recentGroups : data.groups).filter(group =>
    (vendor === null || !vendor || (group.vendor || "其他") === vendor) &&
    [group.name, group.vendor, ...group.routes.map(route => route.model)].join(" ").toLowerCase().includes(query),
  );
  const sections = vendor === null
    ? [{ key: "recent", name: "最近使用", groups: filtered, recent: true }]
    : vendors.map(name => ({
      key: `vendor-${name}`,
      name,
      groups: filtered.filter(group => (group.vendor || "其他") === name),
      recent: false,
    })).filter(section => section.groups.length > 0);
  const selectedGroups = data.groups.filter(group => selected.has(group.id));
  function toggleSelection(ids: number[], checked: boolean) {
    setSelected(previous => {
      const next = new Set(previous);
      for (const id of ids) { if (checked) next.add(id); else next.delete(id); }
      return next;
    });
  }
  async function deleteModels() {
    if (!deleting || deleteBusy) return;
    setDeleteBusy(true); setDeleteResult(null);
    const removed: number[] = [];
    const failed: { id: number; name: string; error: string }[] = [];
    let refreshError = "";
    try {
      for (const group of deleting.groups) {
        try { await api(`/groups/${group.id}`, "DELETE"); removed.push(group.id); }
        catch (error) { failed.push({ id: group.id, name: group.name, error: (error as Error).message }); }
      }
      setSelected(previous => new Set([...previous].filter(id => !removed.includes(id)).concat(failed.map(item => item.id))));
      try { await refresh(); } catch (error) { refreshError = `列表刷新失败，请点击刷新查看最新结果：${(error as Error).message}`; }
      setDeleteResult({ removed: removed.length, failed, refreshError });
    } finally { setDeleteBusy(false); }
  }
  const deleteNotice = deleteResult && <div className="panel model-delete-result" role={deleteResult.failed.length || deleteResult.refreshError ? "alert" : "status"}>
    <p>已删除 {deleteResult.removed} 个模型，失败 {deleteResult.failed.length} 个。</p>
    {deleteResult.failed.length > 0 && <ul className="channel-batch-targets">{deleteResult.failed.map(item => <li key={item.id}>{item.name}：{item.error}</li>)}</ul>}
    {deleteResult.refreshError && <p className="form-error">{deleteResult.refreshError}</p>}
  </div>;
  if (!data.groups.length)
    return (
      <>
        {deleteNotice}
        <div className="panel">
          <Empty
            title="为客户端配置一个统一模型"
            icon={<Workflow size={25} aria-hidden="true" />}
            detail="将统一模型名映射到上游模型，默认手动选择当前使用的路由。"
          />
        </div>
      </>
    );
  return (
    <>
      {deleteNotice}
      <div className="list-toolbar model-toolbar">
        <SearchInput aria-label="搜索模型" placeholder="搜索模型或上游模型名称" value={search} onValueChange={setSearch} />
        <span>{filtered.length} / {data.groups.length} 个模型</span>
      </div>
      {routing.error && <p className="form-error" role="alert">运行状态刷新失败，以下可能为上次结果：{routing.error}</p>}
      <div className="vendor-filters" aria-label="模型分类">
        <button className={vendor === "" ? "selected" : ""} aria-pressed={vendor === ""} onClick={() => setVendor("")}>全部<span>{data.groups.length}</span></button>
        <button className={vendor === null ? "selected" : ""} aria-pressed={vendor === null} onClick={() => setVendor(null)}>最近使用<span>{recentUsage ? recentGroups.length : "—"}</span></button>
        {vendors.map(name => (
          <button key={name} className={vendor === name ? "selected" : ""} aria-pressed={vendor === name} onClick={() => setVendor(name)}>
            {name}<span>{data.groups.filter(group => (group.vendor || "其他") === name).length}</span>
          </button>
        ))}
      </div>
      {selectedGroups.length > 0 && <div className="panel model-batch-toolbar" role="group" aria-label="模型批量操作">
        <label className="checkbox"><ChannelSelection label="选择当前筛选的全部模型" selected={filtered.filter(group => selected.has(group.id)).length} total={filtered.length} disabled={actionsBusy} toggle={checked => toggleSelection(filtered.map(group => group.id), checked)} />全选当前筛选结果</label>
        <span>已选 {selectedGroups.length} 个模型</span>
        <button className="secondary danger" disabled={actionsBusy || !selectedGroups.length} onClick={() => setDeleting({ groups: selectedGroups, all: false })}><Trash2 size={14} />删除所选（{selectedGroups.length}）</button>
        <button className="text-button" disabled={actionsBusy || !selectedGroups.length} onClick={() => setSelected(new Set())}>取消选择</button>
        <button className="secondary danger" disabled={actionsBusy} onClick={() => setDeleting({ groups: [...data.groups], all: true })}><Trash2 size={14} />清空全部模型（{data.groups.length}）</button>
      </div>}
      {sections.map(section => (
        <section className="model-vendor-group" key={section.key} aria-label={`${section.name}模型`}>
          <div className="section-heading"><h2>{section.name}</h2><span>{section.groups.length} 个模型</span></div>
          {section.recent && <p className="field-hint">当前小时及前 23 小时，按已结束请求数排序，最多显示 5 个；包含失败和同名模型测试。</p>}
          {section.recent && recentError && <p className="form-error" role="alert">{recentError}{recentUsage && "当前显示上次结果。"}</p>}
          {section.recent && !section.groups.length && <p className="field-hint">{recentUsage ? "暂无符合条件的最近使用模型。" : recentError ? "暂无可用的最近使用统计。" : "正在读取最近使用统计…"}</p>}
          <div className="model-list">
      {section.groups.map((group) => {
        const usable = group.routes.some(route => (group.strategy !== "manual" || route.id === group.active_route_id) && channelEnabled(data.channels.find(row => row.channel.id === route.channel_id)));
        return (
        <section className="panel" key={group.id}>
          <div className="panel-heading">
            <div className="model-title">
              <ChannelSelection label={`选择模型 ${group.name}`} selected={selected.has(group.id) ? 1 : 0} total={1} disabled={actionsBusy} toggle={checked => toggleSelection([group.id], checked)} />
              <div className="model-icon">
                <RoutingStrategyIcon strategy={group.strategy} size={20} />
              </div>
              <div>
                <h2 className="model-identifier">{group.name}</h2>
                <p>{strategyNames[group.strategy]} · {group.routes.length} 条路由</p>
                {section.recent && <p>近 24 个小时段 · {recentUsage?.find(item => item.name === group.name)?.requests.toLocaleString("zh-CN")} 次请求</p>}
                <GroupRoutingSummary group={group} runtime={routing.states[group.id]} channels={data.channels} />
                {!usable && <span className="badge low model-paused-state">已暂停 · 暂无可用路由</span>}
                <ModelPrice group={group} brief />
                <details className="model-details">
                  <summary>详细信息</summary>
                  <ModelPrice group={group} />
                  {group.routes.length > 1 && (
                    <p className="route-order-hint" id={`route-order-hint-${group.id}`}>
                      拖动左侧手柄排序并自动保存，也可聚焦手柄后使用上下方向键。
                      {group.strategy === "manual"
                        ? "手动模式只调整显示顺序，当前选中路由保持不变。"
                        : group.strategy === "weighted"
                          ? "权重按从上到下设为 N、N−1…1，越靠上分配的请求越多。"
                          : "越靠上越优先，优先级自动设为 0、1、2…"}
                    </p>
                  )}
                </details>
              </div>
            </div>
            <div className="inline-actions">
              {group.strategy === "priority" && group.routes.length > 1 && <RoutingAdvice group={group} channels={data.channels} runtime={routing.states[group.id]} disabled={actionsBusy} dialog={Dialog} refresh={refresh} />}
              <RoutingPreview group={group} disabled={actionsBusy} />
              <button className="secondary" disabled={actionsBusy} onClick={() => edit(group)}>
                <Pencil size={14} />
                编辑
              </button>
              <button
                className="icon-button danger"
                aria-label={`删除 ${group.name}`}
                disabled={actionsBusy}
                onClick={() => setDeleting({ groups: [group], all: false })}
              >
                <Trash2 size={16} />
              </button>
            </div>
          </div>
          {group.strategy === "manual" &&
            !group.routes.some(
              (route) => route.id === group.active_route_id,
            ) && (
              <p className="manual-route-hint">请选择当前使用的上游路由。</p>
            )}
          {order.savingGroup === group.id && (
            <p className="route-order-status" role="status"><LoaderCircle size={14} className="spin" />正在保存顺序…</p>
          )}
          {order.message?.groupID === group.id && (
            <p className={`route-order-status${order.message.error ? " form-error" : ""}`} role={order.message.error ? "alert" : "status"}>
              {order.message.text}
            </p>
          )}
          <div className="table-scroll">
            <Table>
              <thead>
                <tr>
                  <th className="route-order-cell">排序</th>
                  <th>渠道</th>
                  <th>倍率</th>
                  <th>上游模型</th>
                  <th>
                    {group.strategy === "manual"
                      ? "使用状态"
                      : group.strategy === "weighted"
                        ? "权重"
                        : "优先级"}
                  </th>
                  <th>协议</th>
                  <th className="route-remove-cell">操作</th>
                </tr>
              </thead>
              <tbody className={order.draggingGroup === group.id ? "route-sort-active" : undefined}>
                {group.routes.length === 0 && (
                  <tr>
                    <td colSpan={7}>
                      <p className="empty-routes">
                        暂无上游路由，编辑模型以添加其他渠道。
                      </p>
                    </td>
                  </tr>
                )}
                {group.routes.map((route) => {
                  const channel = data.channels.find(
                    (r) => r.channel.id === route.channel_id,
                  );
                  const ch = channel?.channel;
                  const enabled = channelEnabled(channel);
                  return (
                    <tr
                      key={route.id ?? `${route.channel_id}/${route.model}`}
                      data-order-group={group.id}
                      data-route-id={route.id}
                      className={["route-sortable-row", !enabled && "route-disabled", order.rowClass(group, route)].filter(Boolean).join(" ")}
                      style={order.rowStyle(group, route)}
                    >
                      <td className="route-order-cell">
                        <button
                          className="icon-button route-drag-handle"
                          {...order.handleProps(group, route)}
                          disabled={mutating || group.routes.length < 2 || !route.id}
                          aria-label={`调整 ${ch?.name || route.model} 顺序`}
                        >
                          <GripVertical size={18} />
                        </button>
                      </td>
                      <td>
                        {ch ? channelLabel(ch, data.accounts) : "渠道不存在"}
                        <RouteRoutingStatus runtime={routing.states[group.id]?.routes.find(row => row.route_id === route.id)} />
                        {channel?.monitoring_paused && <small className="table-sub channel-monitoring-paused">账户监控已停止，此路由暂停。</small>}
                        {ch && !ch.enabled && <small className="table-sub">{ch.auto_disabled_reason ? `自动停用：${ch.auto_disabled_reason}` : "已停用，不参与转发"}</small>}
                      </td>
                      <ChannelRate row={channel} />
                      <td>
                        <code className="model-identifier">{route.model}</code>
                        <ModelPrice group={group} pricing={route.pricing} compact brief />
                        {(route.pricing || group.price_mode === "manual") && (
                          <details className="model-details route-price-details">
                            <summary>计价详情</summary>
                            <ModelPrice group={group} pricing={route.pricing} compact />
                          </details>
                        )}
                      </td>
                      <td>
                        {group.strategy === "manual" ? (
                          route.id === group.active_route_id ? (
                            <Badge status={enabled ? "ok" : "paused"}>
                              当前使用{enabled ? "" : " · 已暂停"}
                            </Badge>
                          ) : (
                            <Button
                              className="secondary"
                              disabled={!enabled || actionsBusy}
                              busy={switching === route.id}
                              onClick={async () => {
                                setSwitching(route.id!);
                                await run(
                                  () =>
                                    api(
                                      `/groups/${group.id}/selection`,
                                      "PATCH",
                                      { route_id: route.id },
                                    ),
                                  "已切换手动路由",
                                );
                                setSwitching(null);
                              }}
                            >
                              选择此路由
                            </Button>
                          )
                        ) : group.strategy === "weighted" ? (
                          route.weight
                        ) : (
                          route.priority
                        )}
                      </td>
                      <td>
                        {protocolsOf(ch)
                          .map((p) => protocolNames[p])
                          .join(" / ")}
                      </td>
                      <td className="route-remove-cell">
                        <Button
                          className="text-button danger"
                          aria-label={`从 ${group.name} 移除 ${ch?.name || "已删除渠道"} 的 ${route.model} 路由`}
                          aria-haspopup="dialog"
                          disabled={!route.id || actionsBusy}
                          busy={removing === route.id}
                          onClick={() => {
                            if (!route.id) return;
                            const consequence = group.routes.length === 1
                              ? "移除最后一条路由后，将保留模型配置，暂时无法转发请求。"
                              : group.strategy === "manual" && route.id === group.active_route_id
                                ? "移除当前使用的路由后，需要重新选择路由才能转发。"
                                : "";
                            setRouteRemoval({
                              groupID: group.id,
                              routeID: route.id,
                              description: `从模型“${group.name}”移除渠道“${ch ? channelLabel(ch, data.accounts) : "渠道不存在"}”的路由“${route.model}”？`,
                              consequence,
                            });
                          }}
                        >
                          {removing !== route.id && <Trash2 size={15} />}
                          移除
                        </Button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </Table>
          </div>
        </section>
      );})}
          </div>
        </section>
      ))}
      {filtered.length === 0 && vendor !== null && <div className="panel"><Empty icon={<SearchX size={25} aria-hidden="true" />} title="没有匹配的模型" detail="调整厂商分类或搜索名称后重试。" /></div>}
      {routeRemoval && <ConfirmDialog title="移除模型路由" confirmLabel="移除路由" close={() => setRouteRemoval(null)} onConfirm={async () => {
        setRemoving(routeRemoval.routeID);
        try {
          await api(`/groups/${routeRemoval.groupID}/routes/${routeRemoval.routeID}`, "DELETE");
          await run(() => Promise.resolve(), "已从当前模型移除路由");
        } finally {
          setRemoving(null);
        }
      }}>
        <p className="delete-description">{routeRemoval.description}</p>
        {routeRemoval.consequence && <p className="card-warning">{routeRemoval.consequence}</p>}
      </ConfirmDialog>}
      {deleting && <ConfirmDialog title={deleting.all ? "清空全部模型" : "删除模型"} confirmLabel={`确认删除 ${deleting.groups.length} 个模型`} close={() => setDeleting(null)} onConfirm={deleteModels}>
        <p className="delete-description">确认删除以下 {deleting.groups.length} 个模型及其路由配置？删除后，这些模型将无法通过网关调用。</p>
        {deleting.all && <p className="form-error">清空范围包含全部模型，不受当前搜索或厂商筛选限制。</p>}
        <ul className="channel-batch-targets">{deleting.groups.map(group => <li key={group.id}>{group.name}</li>)}</ul>
        <p className="field-hint">渠道配置、渠道保存的模型列表、近期请求及用量统计会保留。</p>
      </ConfirmDialog>}
    </>
  );
}
export function GroupForm({
  group,
  channels,
  accounts,
  close,
  saved,
}: {
  group?: Group;
  channels: ChannelRow[];
  accounts: AccountRow[];
  close: () => void;
  saved: () => Promise<void>;
}) {
  const formID = useId();
  const [name, setName] = useState(group?.name || "");
  const [vendor, setVendor] = useState(group?.vendor || "");
  const [priceMode, setPriceMode] = useState(group?.price_mode || "auto");
  const [priceModel, setPriceModel] = useState(group?.price_model || "");
  const [strategy, setStrategy] = useState(group?.strategy || "manual");
  const [relayConfig, setRelayConfig] = useState(group?.relay_config || { member_max_attempts: 2, member_retry_interval_seconds: 3, member_cooldown_seconds: 60, member_affinity_seconds: 300 });
  const [activeRouteIndex, setActiveRouteIndex] = useState(() =>
    Math.max(
      0,
      group?.routes.findIndex((route) => route.id === group.active_route_id) ??
        0,
    ),
  );
  const [inputPrice, setInputPrice] = useState(
    (group?.input_price_micros || 0) / 1e6,
  );
  const [outputPrice, setOutputPrice] = useState(
    (group?.output_price_micros || 0) / 1e6,
  );
  const [cacheReadPrice, setCacheReadPrice] = useState(group?.pricing?.cache_read == null ? "" : String(group.pricing.cache_read / 1e6));
  const [cacheWritePrice, setCacheWritePrice] = useState(group?.pricing?.cache_write == null ? "" : String(group.pricing.cache_write / 1e6));
  const [cacheWrite1hPrice, setCacheWrite1hPrice] = useState(group?.pricing?.cache_write_1h == null ? "" : String(group.pricing.cache_write_1h / 1e6));
  const [routes, setRoutes] = useState<Route[]>(
    group?.routes || [
      {
        channel_id: channels.find(channelEnabled)?.channel.id || 0,
        model: "",
        weight: 1,
        priority: 0,
      },
    ],
  );
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const setRoute = (index: number, key: keyof Route, value: string | number) =>
    setRoutes((previous) =>
      previous.map((r, i) => (i === index ? { ...r, [key]: value } : r)),
    );
  return (
    <Dialog title={group ? "编辑模型路由" : "添加模型路由"} close={close} className="model-route-dialog">
      <form
        id={formID}
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          try {
            await api(
              group ? `/groups/${group.id}` : "/groups",
              group ? "PUT" : "POST",
              {
                name,
                vendor,
                price_mode: priceMode,
                price_model: priceModel,
                strategy,
                relay_config: relayConfig,
                expected_route_revision: group?.route_revision,
                input_price_micros: Math.round(inputPrice * 1e6),
                output_price_micros: Math.round(outputPrice * 1e6),
                pricing: {
                  cache_read: cacheReadPrice === "" ? null : Math.round(Number(cacheReadPrice) * 1e6),
                  cache_write: cacheWritePrice === "" ? null : Math.round(Number(cacheWritePrice) * 1e6),
                  cache_write_1h: cacheWrite1hPrice === "" ? null : Math.round(Number(cacheWrite1hPrice) * 1e6),
                },
                routes,
                ...(strategy === "manual"
                  ? { active_route_index: activeRouteIndex }
                  : {}),
              },
            );
            await saved();
            close();
          } catch (e) {
            setError((e as Error).message);
          } finally {
            setBusy(false);
          }
        }}
      >
        <div className="form-grid">
          <Field label="客户端模型名">
            <Input
              autoFocus
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="例如 my-assistant"
            />
          </Field>
          <Field label="调度策略">
            {field => <Select
              {...field}
              value={strategy}
              onValueChange={setStrategy}
              options={strategyOptions}
            />}
          </Field>
          {strategy === "priority" && <fieldset className="full group-relay-config"><legend>故障转移设置</legend><div className="form-grid">
            <Field label="单成员总尝试次数" hint="包含首次请求；耗尽后再切换其他成员。"><input type="number" required min={1} max={32} value={relayConfig.member_max_attempts} onChange={event => setRelayConfig({ ...relayConfig, member_max_attempts: Number(event.target.value) })} /></Field>
            <Field label="同成员重试间隔（秒）" hint="等待和每次尝试都计入整次请求预算。"><input type="number" required min={1} max={3600} value={relayConfig.member_retry_interval_seconds} onChange={event => setRelayConfig({ ...relayConfig, member_retry_interval_seconds: Number(event.target.value) })} /></Field>
            <Field label="成员失败冷却（秒）" hint="尝试耗尽后暂时跳过该成员。"><input type="number" required min={1} max={3600} value={relayConfig.member_cooldown_seconds} onChange={event => setRelayConfig({ ...relayConfig, member_cooldown_seconds: Number(event.target.value) })} /></Field>
            <Field label="切换后亲和时间（秒）" hint="备用成员成功后保持使用；0 表示关闭。"><input type="number" required min={0} max={86400} value={relayConfig.member_affinity_seconds} onChange={event => setRelayConfig({ ...relayConfig, member_affinity_seconds: Number(event.target.value) })} /></Field>
          </div></fieldset>}
          <Field label="模型厂商" hint="可手动填写，留空时根据模型名称识别。">
            <Input list="model-vendor-options" value={vendor} onChange={event => setVendor(event.target.value)} placeholder="自动识别" />
            <datalist id="model-vendor-options">
              {["OpenAI", "Anthropic", "Google", "DeepSeek", "xAI", "Moonshot AI", "智谱", "MiniMax", "阿里云", "Mistral", "Meta", "Cohere", "字节跳动", "百度", "腾讯", "阶跃星辰", "其他"].map(name => <option key={name} value={name} />)}
            </datalist>
          </Field>
          <Field label="计价方式">
            {field => <Select {...field} value={priceMode} onValueChange={value => setPriceMode(value === "manual" ? "manual" : "auto")} options={priceModeOptions} />}
          </Field>
          {priceMode === "auto" && (
            <div className="full"><Field label="计价模型" hint="留空按模型名称或上游模型精确匹配，也可填写来源中的完整标识，例如 deepseek/deepseek-v4-pro。">
              <Input value={priceModel} onChange={event => setPriceModel(event.target.value)} placeholder="自动匹配" />
            </Field></div>
          )}
          <Field label="输入价格（美元 / 百万 Token）">
            <input
              className="financial-number"
              disabled={priceMode === "auto"}
              required
              type="number"
              min="0"
              step="0.000001"
              value={inputPrice}
              onChange={(e) => setInputPrice(Number(e.target.value))}
            />
          </Field>
          <Field label="输出价格（美元 / 百万 Token）">
            <input
              className="financial-number"
              disabled={priceMode === "auto"}
              required
              type="number"
              min="0"
              step="0.000001"
              value={outputPrice}
              onChange={(e) => setOutputPrice(Number(e.target.value))}
            />
          </Field>
          <Field label="缓存读取价格（美元 / 百万 Token）" hint="留空表示未知；0 表示免费。">
            <input className="financial-number" disabled={priceMode === "auto"} type="number" min="0" max="1000000" step="0.000001" value={cacheReadPrice} placeholder="未提供" onChange={(event) => setCacheReadPrice(event.target.value)} />
          </Field>
          <Field label="缓存写入 5分钟（美元 / 百万 Token）" hint="用于默认缓存写入。">
            <input className="financial-number" disabled={priceMode === "auto"} type="number" min="0" max="1000000" step="0.000001" value={cacheWritePrice} placeholder="未提供" onChange={(event) => setCacheWritePrice(event.target.value)} />
          </Field>
          <Field label="缓存写入 1小时（美元 / 百万 Token）" hint="上游报告 1 小时缓存写入时使用。">
            <input className="financial-number" disabled={priceMode === "auto"} type="number" min="0" max="1000000" step="0.000001" value={cacheWrite1hPrice} placeholder="未提供" onChange={(event) => setCacheWrite1hPrice(event.target.value)} />
          </Field>
        </div>
        <div className="route-editor-heading">
          <h3>上游路由</h3>
          <button
            className="text-button"
            type="button"
            onClick={() =>
              setRoutes((previous) => [
                ...previous,
                {
                  channel_id: channels.find(channelEnabled)?.channel.id || 0,
                  model: "",
                  weight: 1,
                  priority: previous.length,
                },
              ])
            }
          >
            <Plus size={15} />
            添加
          </button>
        </div>
        {routes.map((route, index) => (
          <div className="route-editor" key={index}>
            <Field label="渠道">
              <select
                required
                value={route.channel_id || ""}
                onChange={(e) =>
                  setRoute(index, "channel_id", Number(e.target.value))
                }
              >
                <option value="" disabled>
                  选择渠道
                </option>
                {channels.map((row) => (
                  <option key={row.channel.id} value={row.channel.id} disabled={!channelEnabled(row)}>
                    {channelLabel(row.channel, accounts)}
                    {row.monitoring_paused ? "（监控已停止）" : !row.channel.enabled ? "（已停用）" : ""}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="上游模型">
              <Input
                required
                list={`channel-models-${index}`}
                value={route.model}
                onChange={(e) => setRoute(index, "model", e.target.value)}
              />
              <datalist id={`channel-models-${index}`}>
                {channelModelNames(channels.find((c) => c.channel.id === route.channel_id)?.channel.models).map(
                  (model) => <option key={model} value={model} />,
                )}
              </datalist>
            </Field>
            {strategy === "manual" ? (
              <label className="checkbox manual-route-choice">
                <input
                  type="radio"
                  name="manual-route"
                  aria-label={`使用第 ${index + 1} 条路由`}
                  checked={activeRouteIndex === index}
                  disabled={!channelEnabled(channels.find((row) => row.channel.id === route.channel_id))}
                  onChange={() => setActiveRouteIndex(index)}
                />
                当前使用
              </label>
            ) : (
              <Field label={strategy === "weighted" ? "权重" : "优先级"}>
                <input
                  required
                  type="number"
                  min={strategy === "weighted" ? 1 : 0}
                  max={strategy === "weighted" ? 1000 : 10000}
                  value={
                    strategy === "weighted" ? route.weight : route.priority
                  }
                  onChange={(e) =>
                    setRoute(
                      index,
                      strategy === "weighted" ? "weight" : "priority",
                      Number(e.target.value),
                    )
                  }
                />
              </Field>
            )}
            <button
              className="icon-button danger"
              aria-label="移除路由"
              disabled={routes.length === 1}
              type="button"
              onClick={() => {
                setRoutes((previous) => previous.filter((_, i) => i !== index));
                setActiveRouteIndex((previous) =>
                  previous === index
                    ? 0
                    : previous > index
                      ? previous - 1
                      : previous,
                );
              }}
            >
              <Trash2 size={16} />
            </button>
          </div>
        ))}
        <p className="field-hint">
          {strategy === "manual"
            ? "固定使用选中的上游路由，可在模型列表中手动切换。上游故障时需选择其他路由。"
            : strategy === "weighted"
              ? "健康渠道按权重分摊请求。例如权重 3 和 1 对应约 75% 与 25%。"
              : "优先级数字越小越优先。临时失败先重试当前成员，耗尽后再切换；备用成功后保持亲和，期满只允许单个请求探测恢复。"}
        </p>
      </form>
      {error && <p className="form-error" role="alert">{error}</p>}
      <div className="form-footer">
        <Button variant="outline" type="button" onClick={close}>取消</Button>
        <Button
          variant="default"
          busy={busy}
          form={formID}
          type="submit"
          disabled={!channels.length}
        >
          保存路由
        </Button>
      </div>
    </Dialog>
  );
}
