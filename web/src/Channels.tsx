import { useEffect, useRef, useState } from "react";
import { ArrowDownToLine, ArrowUpToLine, ChevronRight, Pencil, Plus, RefreshCw, SearchX, Trash2, Unplug } from "lucide-react";
import { api, channelEnabled, protocolNames, type Account, type AccountRow, type Channel, type ChannelBatchInput, type ChannelBatchResult, type ChannelRow, type Data, type UpstreamRate } from "./api";
import ChannelBatch, { ChannelSelection } from "./ChannelBatch";
import ChannelModelEditor, { channelModelNames } from "./ChannelModelEditor";
import ChannelModelSync from "./ChannelModelSync";
import { expectedChannelRouteGroups, previewChannelRouteOrder, type ChannelRouteOrderDirection, type ChannelRouteOrderPreview } from "./channelRouteOrder";
import { channelModelChanges } from "./channelModels";
import { Badge, Button, ConfirmDialog, Dialog, Empty, Field, SearchInput } from "./WorkspaceControls";
import { Switch } from "./ui/switch";
import { Table } from "./ui/table";
import { date, multiplier, protocolsOf, relativeTime } from "./workspaceFormat";

export function Channels({
  data,
  account,
  edit,
  create,
  openAccount,
  run,
  remove,
  batch,
}: {
  data: Data;
  account?: Account;
  edit: (row: ChannelRow, showModels?: boolean) => void;
  create: (account: Account | null) => void;
  openAccount: (account: Account) => void;
  run: (f: () => Promise<unknown>, s?: string) => Promise<void>;
  remove: (channel: Channel) => Promise<void>;
  batch: (input: ChannelBatchInput) => Promise<ChannelBatchResult>;
}) {
  const [search, setSearch] = useState("");
  const [deleting, setDeleting] = useState<Channel | null>(null);
  const [selected, setSelected] = useState<number[]>([]);
  const [batchBusy, setBatchBusy] = useState(false);
  const [syncing, setSyncing] = useState<Channel[] | null>(null);
  const [routeOrder, setRouteOrder] = useState<{
    channel: Channel;
    direction: ChannelRouteOrderDirection;
    preview: ChannelRouteOrderPreview;
  } | null>(null);
  const [selectManual, setSelectManual] = useState(false);
  const [toggleError, setToggleError] = useState("");
  async function toggleChannel(channel: Channel) {
    setBatchBusy(true);
    setToggleError("");
    try {
      const result = await batch({
        ids: [channel.id],
        action: channel.enabled ? "disable" : "enable",
      });
      if (result.failed) {
        throw new Error(result.results[0]?.error || "更新渠道状态失败");
      }
    } catch (error) {
      setToggleError(`渠道“${channel.name}”：${(error as Error).message}`);
    } finally {
      setBatchBusy(false);
    }
  }
  async function acknowledgeModels(row: ChannelRow) {
    setBatchBusy(true);
    setToggleError("");
    try {
      await api(`/channels/${row.channel.id}/models/acknowledge`, "POST", { revision: row.models_revision });
      await run(() => Promise.resolve(), "已确认模型变化，当前选择保持不变");
    } catch (error) {
      setToggleError(`渠道“${row.channel.name}”：${(error as Error).message}`);
    } finally {
      setBatchBusy(false);
    }
  }
  const affectedGroups = deleting
    ? data.groups
        .filter((group) =>
          group.routes.some((route) => route.channel_id === deleting.id),
        )
        .map((group) => ({
          name: group.name,
          remaining: group.routes.filter(
            (route) => route.channel_id !== deleting.id,
          ).length,
        }))
    : [];
  const query = search.trim().toLowerCase();
  const scoped = account
    ? data.channels.filter((row) => row.channel.account_id === account.id)
    : data.channels;
  useEffect(() => {
    const ids = new Set(
      data.channels
        .filter((row) => !account || row.channel.account_id === account.id)
        .map((row) => row.channel.id),
    );
    setSelected((previous) => previous.filter((id) => ids.has(id)));
  }, [data.channels, account?.id]);
  const groups: { account: Account | null; rows: ChannelRow[] }[] = account
    ? [{ account, rows: scoped }]
    : [
        ...data.accounts.map((row) => ({
          account: row.account,
          rows: scoped.filter(
            (channel) => channel.channel.account_id === row.account.id,
          ),
        })),
        {
          account: null,
          rows: scoped.filter((row) => row.channel.account_id == null),
        },
      ];
  const visibleGroups = groups
    .map((group) => ({
      ...group,
      rows: group.rows.filter((row) =>
        [
          group.account?.name || "直连供应商",
          group.account?.base_url || "",
          row.channel.name,
          row.channel.base_url,
          row.channel.models,
          ...protocolsOf(row.channel).map(
            (protocol) => protocolNames[protocol],
          ),
        ]
          .join(" ")
          .toLowerCase()
          .includes(query),
      ),
    }))
    .filter((group) => group.rows.length > 0 || (account && !query));
  const visibleCount = visibleGroups.reduce(
    (total, group) => total + group.rows.length,
    0,
  );
  const visibleIDs = visibleGroups.flatMap((group) =>
    group.rows.map((row) => row.channel.id),
  );
  const selectedChannels = scoped
    .filter((row) => selected.includes(row.channel.id))
    .map((row) => row.channel);
  const routeChannelIDs = new Set(data.groups.flatMap((group) => group.routes.map((route) => route.channel_id)));
  const routeOrderPreview = routeOrder?.preview;
  const orderChannelAvailable = routeOrder
    ? channelEnabled(data.channels.find((row) => row.channel.id === routeOrder.channel.id))
    : false;
  const switchableManualModels = routeOrderPreview && orderChannelAvailable
    ? routeOrderPreview.manualModels - routeOrderPreview.selectedManualModels
    : 0;
  function toggleSelection(ids: number[], checked: boolean) {
    setSelected((previous) =>
      checked
        ? [...new Set([...previous, ...ids])]
        : previous.filter((id) => !ids.includes(id)),
    );
  }
  function openRouteOrder(channel: Channel, direction: ChannelRouteOrderDirection) {
    setSelectManual(false);
    setRouteOrder({ channel, direction, preview: previewChannelRouteOrder(data.groups, channel.id, direction) });
  }
  async function applyRouteOrder() {
    if (!routeOrder || batchBusy) return;
    setBatchBusy(true);
    try {
      const result = await api<{
        model_count: number;
        reordered_models: number;
        moved_routes: number;
        selected_models: number;
        unavailable_manual_models: number;
      }>(`/channels/${routeOrder.channel.id}/routes/order`, "PATCH", {
        direction: routeOrder.direction,
        select_manual: routeOrder.direction === "top" && selectManual,
        expected_groups: expectedChannelRouteGroups(routeOrder.preview.groups, routeOrder.channel.id),
      });
      const parts = [
        `${routeOrder.direction === "top" ? "置顶" : "置底"}完成，${result.model_count} 个关联模型中有 ${result.reordered_models} 个调整顺序，${result.moved_routes} 条路由位置变化`,
      ];
      if (routeOrder.direction === "top" && selectManual) {
        parts.push(`手动切换 ${result.selected_models} 个模型`);
        if (result.unavailable_manual_models > 0) {
          parts.push(`${result.unavailable_manual_models} 个模型因渠道或账户不可用而未切换`);
        }
      }
      await run(() => Promise.resolve(), parts.join("；"));
    } finally {
      setBatchBusy(false);
    }
  }
  return (
    <>
      <div className="list-toolbar channel-toolbar">
        <SearchInput
          aria-label="搜索渠道"
          placeholder="搜索账户、渠道、模型或协议"
          value={search}
          disabled={batchBusy}
          onValueChange={value => {
            setSearch(value);
            setSelected([]);
          }}
        />
        <span>
          {query ? `${visibleCount} / ${scoped.length}` : scoped.length} 条渠道
        </span>
      </div>
      {toggleError && <p className="form-error" role="alert">{toggleError}</p>}
      {(selectedChannels.length > 0 || batchBusy) && (
        <div className="channel-batch-panel">
          <div className="channel-batch-selection">
            <label className="checkbox">
              <ChannelSelection
                label="选择当前筛选的全部渠道"
                selected={
                  visibleIDs.filter((id) => selected.includes(id)).length
                }
                total={visibleCount}
                disabled={batchBusy}
                toggle={(checked) => toggleSelection(visibleIDs, checked)}
              />
              {query ? "全选筛选结果" : "全选当前列表"}
            </label>
            <span>已选 {selectedChannels.length} 条渠道</span>
            <button
              className="text-button"
              disabled={batchBusy || selected.length === 0}
              onClick={() => setSelected([])}
            >
              清空选择
            </button>
          </div>
          <ChannelBatch
            channels={selectedChannels}
            sync={() => setSyncing(selectedChannels)}
            groups={data.groups}
            busy={batchBusy}
            setBusy={setBatchBusy}
            execute={batch}
            completed={(result) =>
              setSelected(
                result.results
                  .filter((item) => !item.success)
                  .map((item) => item.id),
              )
            }
          />
        </div>
      )}
      {visibleGroups.length === 0 ? (
        <div className="panel">
          <Empty
            title={query ? "没有匹配的渠道" : "尚未添加转发渠道"}
            icon={query ? <SearchX size={25} aria-hidden="true" /> : <Unplug size={25} aria-hidden="true" />}
            detail={
              query
                ? "试试其他名称、模型或协议。"
                : "从上游账户进入渠道管理，或添加直连供应商。"
            }
          />
        </div>
      ) : (
        <div className="channel-groups">
          {visibleGroups.map((group) => (
            <details
              className="panel channel-group"
              key={`${group.account?.id || "direct"}:${query}`}
              open={!!account || !!query}
              aria-label={`${group.account?.name || "直连供应商"}的渠道`}
            >
              <summary
                className="panel-heading channel-group-heading"
                aria-label={`${group.account?.name || "直连供应商"}的渠道，${group.rows.length}条`}
              >
                <div className="channel-group-title">
                  <ChevronRight
                    size={18}
                    className="channel-group-chevron"
                    aria-hidden="true"
                  />
                  <div>
                    <h2>
                      {group.account && !account ? (
                        <button
                          className="channel-group-name"
                          onClick={(event) => {
                            event.preventDefault();
                            openAccount(group.account!);
                          }}
                        >
                          {group.account.name}
                          <ChevronRight size={15} />
                        </button>
                      ) : (
                        group.account?.name || "直连供应商"
                      )}
                    </h2>
                    {group.account && <p>{group.account.base_url}</p>}
                  </div>
                </div>
                <div className="inline-actions">
                  <span className="channel-count">
                    {group.rows.length} 条渠道
                  </span>
                  <button
                    className="secondary"
                    disabled={batchBusy}
                    onClick={(event) => {
                      event.preventDefault();
                      create(group.account);
                    }}
                  >
                    <Plus size={15} />
                    添加渠道
                  </button>
                </div>
              </summary>
              {group.rows.length ? (
                <ChannelTable
                  rows={group.rows}
                  routeChannelIDs={routeChannelIDs}
                  edit={edit}
                  sync={(channel) => setSyncing([channel])}
                  toggle={toggleChannel}
                  acknowledge={acknowledgeModels}
                  selected={selected}
                  busy={batchBusy}
                  selectionLabel={`选择${group.account?.name || "直连供应商"}的全部渠道`}
                  select={toggleSelection}
                  remove={setDeleting}
                  order={openRouteOrder}
                />
              ) : (
                <Empty
                  title="该账户还没有渠道"
                  icon={<Unplug size={25} aria-hidden="true" />}
                  detail="点击添加渠道，账户归属与站点地址会自动填入。"
                />
              )}
            </details>
          ))}
        </div>
      )}
      {syncing && (
        <Dialog
          title={syncing.length === 1 ? `同步 ${syncing[0].name} 的模型` : "批量同步渠道模型"}
          close={() => { if (!batchBusy) setSyncing(null); }}
        >
          <ChannelModelSync
            channels={syncing}
            busy={batchBusy}
            setBusy={setBatchBusy}
            close={() => setSyncing(null)}
            saved={(count) => run(() => Promise.resolve(), `已同步 ${count} 条渠道的所选模型`)}
          />
        </Dialog>
      )}
      {deleting && (
        <ConfirmDialog title="删除转发渠道" confirmLabel="删除渠道" close={() => setDeleting(null)} onConfirm={() => remove(deleting)}>
          <p className="delete-description">
            确认删除渠道“{deleting.name}
            ”？此操作会删除本地渠道配置及其模型路由引用。
          </p>
          {affectedGroups.length > 0 && (
            <div className="delete-references">
              <p>以下模型会移除该渠道</p>
              <ul>
                {affectedGroups.map((group) => (
                  <li key={group.name}>
                    {group.name}
                    <span>删除后剩余 {group.remaining} 条路由</span>
                  </li>
                ))}
              </ul>
              {affectedGroups.some((group) => group.remaining === 0) && (
                <p className="form-error">
                  剩余 0 条路由的模型将暂时无法转发。
                </p>
              )}
            </div>
          )}
        </ConfirmDialog>
      )}
      {routeOrder && routeOrderPreview && (
        <ConfirmDialog
          title={routeOrder.direction === "top" ? "全部模型路由置顶" : "全部模型路由置底"}
          confirmLabel={routeOrder.direction === "top" ? "确认置顶路由" : "确认置底路由"}
          destructive={false}
          disabled={batchBusy || routeOrderPreview.modelCount === 0 || (
            routeOrderPreview.reorderedModels === 0 &&
            !(routeOrder.direction === "top" && selectManual && switchableManualModels > 0)
          )}
          close={() => setRouteOrder(null)}
          onConfirm={applyRouteOrder}
        >
          <div className="channel-route-order-confirm">
            <p><strong>渠道</strong> {routeOrder.channel.name}</p>
            <p>
              已关联 {routeOrderPreview.modelCount} 个模型，需调整 {routeOrderPreview.reorderedModels} 个，
              已在目标位置 {routeOrderPreview.unchangedModels} 个。
            </p>
            <p>预计改变 {routeOrderPreview.movedRoutes} 条路由的位置。</p>
            {routeOrderPreview.priorityModels > 0 && <p>优先模式将调整故障切换顺序。</p>}
            {routeOrderPreview.weightedModels > 0 && <p className="form-error">加权模式将按新顺序重算权重，可能改变各路由的分配概率。</p>}
            {routeOrderPreview.reorderedManualModels > 0 && <p>手动模式将调整列表显示顺序{!(routeOrder.direction === "top" && selectManual) && "，当前手选保持不变"}。</p>}
            {routeOrderPreview.modelCount > 0 && routeOrderPreview.reorderedModels === 0 && <p>关联路由均已在目标位置，无需调整顺序。</p>}
            {routeOrder.direction === "top" && (
              <div className="channel-route-order-manual">
                <label className="checkbox">
                  <input
                    type="checkbox"
                    checked={selectManual}
                    disabled={batchBusy || routeOrderPreview.manualModels === 0 || !orderChannelAvailable}
                    onChange={(event) => setSelectManual(event.target.checked)}
                  />
                  同时将手动模式的模型切换至该渠道
                </label>
                {!orderChannelAvailable
                  ? <small>渠道或所属账户不可用，无法切换手动路由。</small>
                  : routeOrderPreview.manualModels === 0
                    ? <small>没有关联手动模式模型。</small>
                    : <small>当前有 {switchableManualModels} 个模型可切换，已选中该渠道的模型会保持原选择。</small>}
              </div>
            )}
            {routeOrderPreview.modelCount === 0 && <p className="form-error">该渠道没有关联模型路由。</p>}
          </div>
        </ConfirmDialog>
      )}
    </>
  );
}

export function ChannelRate({ row }: { row?: ChannelRow }) {
  const rate = row?.rate;
  const customMultiplier = row?.channel.custom_multiplier;
  const currentMultiplier = customMultiplier ?? rate?.multiplier ?? null;
  return (
    <td className="channel-rate">
      <strong>{currentMultiplier == null ? "—" : multiplier(currentMultiplier)}</strong>
      {row && (
        <small className="table-sub" title={rate?.group}>
          {customMultiplier != null ? "自定义倍率" : rate?.group ||
            (row.channel.account_id ? "未匹配上游分组" : "未关联账户")}
        </small>
      )}
      {customMultiplier != null && rate?.multiplier != null && customMultiplier !== rate.multiplier && (
        <small className="table-sub">采集 {multiplier(rate.multiplier)}</small>
      )}
      {customMultiplier == null && rate?.base_multiplier != null &&
        rate.multiplier != null &&
        rate.base_multiplier !== rate.multiplier && (
          <small className="table-sub">
            基础 {multiplier(rate.base_multiplier)}
          </small>
        )}
      {row?.rate_stale && (
        <small className="table-sub">{customMultiplier != null ? "倍率采集失败，自定义值仍生效" : "上次采集，最新倍率采集失败"}</small>
      )}
    </td>
  );
}

function ChannelTable({
  rows,
  routeChannelIDs,
  edit,
  sync,
  toggle,
  acknowledge,
  remove,
  selected,
  busy,
  selectionLabel,
  select,
  order,
}: {
  rows: ChannelRow[];
  routeChannelIDs: Set<number>;
  edit: (row: ChannelRow, showModels?: boolean) => void;
  sync: (channel: Channel) => void;
  toggle: (channel: Channel) => Promise<void>;
  acknowledge: (row: ChannelRow) => Promise<void>;
  remove: (channel: Channel) => void;
  selected: number[];
  busy: boolean;
  selectionLabel: string;
  select: (ids: number[], checked: boolean) => void;
  order: (channel: Channel, direction: ChannelRouteOrderDirection) => void;
}) {
  return (
    <div className="table-scroll channel-table-scroll">
      <Table>
        <thead>
          <tr>
            <th className="channel-selection-cell">
              <ChannelSelection
                label={selectionLabel}
                selected={
                  rows.filter((row) => selected.includes(row.channel.id)).length
                }
                total={rows.length}
                disabled={busy}
                toggle={(checked) =>
                  select(
                    rows.map((row) => row.channel.id),
                    checked,
                  )
                }
              />
            </th>
            <th>渠道</th>
            <th>上游协议</th>
            <th>倍率</th>
            <th>模型</th>
            <th>状态</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => {
            const channel = row.channel;
            const hasRoutes = routeChannelIDs.has(channel.id);
            const cooling = new Date(row.cooldown_until).getTime() > Date.now();
            const models = channelModelNames(channel.models);
            const changes = channelModelChanges(channel);
            const changed = changes.added.length > 0 || changes.removed.length > 0;
            return (
              <tr key={channel.id}>
                <td className="channel-selection-cell">
                  <input
                    className="key-selection"
                    type="checkbox"
                    aria-label={`选择渠道 ${channel.name}`}
                    disabled={busy}
                    checked={selected.includes(channel.id)}
                    onChange={(event) =>
                      select([channel.id], event.target.checked)
                    }
                  />
                </td>
                <td>
                  <strong>{channel.name}</strong>
                  <small className="table-sub" title={channel.base_url}>
                    {channel.base_url}
                  </small>
                </td>
                <td>
                  <span className="badge">
                    {protocolsOf(channel)
                      .map((protocol) => protocolNames[protocol])
                      .join(" / ")}
                  </span>
                </td>
                <ChannelRate row={row} />
                <td>
                  <button
                    type="button"
                    className="text-button"
                    aria-label={`管理 ${channel.name} 的模型`}
                    disabled={busy}
                    onClick={() => edit(row, true)}
                  >
                    {models.length} 个模型
                  </button>
                  <button
                    className="icon-button"
                    aria-label={`同步 ${channel.name} 模型`}
                    disabled={busy}
                    onClick={() => sync(channel)}
                  >
                    <RefreshCw size={14} />
                  </button>
                  {channel.models_checked_at && <small className="table-sub" title={`上次成功检查：${date(channel.models_checked_at)}`}>已检查 · {relativeTime(channel.models_checked_at)}</small>}
                  {changed && <details className="discovered-models"><summary>{[changes.added.length ? `新增 ${changes.added.length} 个` : "", changes.removed.length ? `未返回 ${changes.removed.length} 个` : ""].filter(Boolean).join(" · ")}</summary>
                    {changes.added.length > 0 && <p>上游新增：{changes.added.join("、")}</p>}
                    {changes.removed.length > 0 && <p>上游未返回：{changes.removed.map(model => models.includes(model) ? `${model}（已选）` : model).join("、")}</p>}
                    <small>相对上次确认结果的变化，当前选择保持不变。</small>
                    <div className="discovered-model-actions">
                      <button className="text-button" type="button" disabled={busy} onClick={() => sync(channel)}>查看并同步</button>
                      <button className="text-button" type="button" disabled={busy} onClick={() => void acknowledge(row)}>保持当前选择</button>
                    </div>
                  </details>}
                  {!changed && changes.missing.length > 0 && <small className="table-sub" title={changes.missing.join("、")}>已保留 {changes.missing.length} 个上游未返回的模型</small>}
                  {channel.models_sync_error && <small className="table-sub price-match-error">发现失败：{channel.models_sync_error}</small>}
                </td>
                <td>
                  <div className="channel-state">
                    <Switch
                      className="channel-switch"
                      aria-label={`${channel.name} 启用状态`}
                      checked={channelEnabled(row)}
                      title={row.monitoring_paused ? "请先恢复上游账户监控" : channel.enabled ? "点击停用此渠道" : "点击启用此渠道"}
                      disabled={busy || row.monitoring_paused}
                      onCheckedChange={() => toggle(channel)}
                    />
                  <Badge
                    status={
                      row.monitoring_paused ? "low" : !channel.enabled ? "paused" : cooling ? "low" : "ok"
                    }
                  >
                    {row.monitoring_paused ? "监控已停止"
                      : !channel.enabled
                      ? channel.auto_disabled_reason ? "自动停用" : "已停用"
                      : cooling
                        ? "冷却中"
                        : "已启用"}
                  </Badge>
                  </div>
                  {row.monitoring_paused && <small className="table-sub channel-monitoring-paused">关联路由暂停，恢复账户监控后解除。</small>}
                  {!channel.enabled && channel.auto_disabled_reason && (
                    <small className="table-sub channel-auto-disabled" title={channel.auto_disabled_reason}>
                      {channel.auto_disabled_reason}
                    </small>
                  )}
                  {cooling && (
                    <small className="table-sub">{row.last_error}</small>
                  )}
                </td>
                <td>
                  <div className="inline-actions channel-route-order-actions">
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`将 ${channel.name} 的全部模型路由置顶`}
                      aria-haspopup="dialog"
                      title={hasRoutes ? "全部模型路由置顶" : "该渠道没有关联模型路由"}
                      disabled={busy || !hasRoutes}
                      onClick={() => order(channel, "top")}
                    >
                      <ArrowUpToLine size={16} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`将 ${channel.name} 的全部模型路由置底`}
                      aria-haspopup="dialog"
                      title={hasRoutes ? "全部模型路由置底" : "该渠道没有关联模型路由"}
                      disabled={busy || !hasRoutes}
                      onClick={() => order(channel, "bottom")}
                    >
                      <ArrowDownToLine size={16} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className="icon-button"
                      aria-label={`编辑 ${channel.name}`}
                      disabled={busy}
                      onClick={() => edit(row)}
                    >
                      <Pencil size={16} />
                    </button>
                    <button
                      type="button"
                      className="icon-button danger"
                      aria-label={`删除 ${channel.name}`}
                      disabled={busy}
                      onClick={() => remove(channel)}
                    >
                      <Trash2 size={16} />
                    </button>
                  </div>
                  {!hasRoutes && <small className="table-sub">暂无关联模型路由</small>}
                </td>
              </tr>
            );
          })}
        </tbody>
      </Table>
    </div>
  );
}

export function ChannelForm({
  row,
  showModels = false,
  accounts,
  initialAccount,
  close,
  saved,
}: {
  row?: ChannelRow;
  showModels?: boolean;
  accounts: AccountRow[];
  initialAccount?: Account;
  close: () => void;
  saved: () => Promise<void>;
}) {
  const [form, setForm] = useState(() => ({
    name: "",
    account_id: initialAccount?.id ?? null,
    custom_multiplier: null,
    base_url: initialAccount?.base_url || "",
    enabled: true,
    use_proxy: initialAccount?.use_proxy ?? false,
    timeout_seconds: 120,
    cooldown_seconds: 60,
    ...row?.channel,
    protocols: row ? protocolsOf(row.channel) : Object.keys(protocolNames),
    api_key: "",
  }));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [models, setModels] = useState(() => channelModelNames(row?.channel.models));
  const [modelsDirty, setModelsDirty] = useState(false);
  const modelsSection = useRef<HTMLDetailsElement>(null);
  useEffect(() => {
    if (showModels) modelsSection.current?.scrollIntoView({ block: "start" });
  }, [showModels]);
  const [keySource, setKeySource] = useState(
    !row && initialAccount ? "upstream" : "manual",
  );
  const [upstreamGroups, setUpstreamGroups] = useState<UpstreamRate[]>([]);
  const [groupID, setGroupID] = useState("");
  const [groupError, setGroupError] = useState("");
  const [groupLoading, setGroupLoading] = useState(false);
  const [groupReload, setGroupReload] = useState(0);
  const requestID = useRef("");
  const linkedAccount = accounts.find(item => item.account.id === form.account_id)?.account;
  const canGenerateKey = !row && !!linkedAccount;
  const createUpstream = canGenerateKey && keySource === "upstream";
  useEffect(() => {
    if (!createUpstream) return;
    let active = true;
    setUpstreamGroups([]);
    setGroupID("");
    setGroupError("");
    setGroupLoading(true);
    api<UpstreamRate[]>(`/accounts/${form.account_id}/upstream-groups`)
      .then((groups) => {
        if (active)
          setUpstreamGroups(
            groups.filter((group) => group.group_id !== "auto"),
          );
      })
      .catch((error) => {
        if (active) setGroupError((error as Error).message);
      })
      .finally(() => {
        if (active) setGroupLoading(false);
      });
    return () => {
      active = false;
    };
  }, [createUpstream, form.account_id, groupReload]);
  const set = (key: string, value: unknown) =>
    setForm((previous) => ({ ...previous, [key]: value }));
  return (
    <Dialog title={row ? "编辑转发渠道" : "添加转发渠道"} close={close} closeDisabled={busy && createUpstream}>
      <form
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError("");
          try {
            if (createUpstream && !requestID.current) {
              requestID.current = Array.from(
                crypto.getRandomValues(new Uint8Array(16)),
                (byte) => byte.toString(16).padStart(2, "0"),
              ).join("");
            }
            const payload = {
              ...form,
              models: modelsDirty ? models : undefined,
              expected_models: modelsDirty ? row?.channel.models || "" : undefined,
            };
            await api(
              createUpstream
                ? `/accounts/${form.account_id}/create-channel`
                : row
                  ? `/channels/${row.channel.id}`
                  : "/channels",
              row ? "PUT" : "POST",
              createUpstream
                ? { ...payload, api_key: undefined, group_id: groupID, request_id: requestID.current }
                : payload,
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
          <Field label="渠道名称">
            <input
              autoFocus
              required
              disabled={busy}
              value={form.name}
              onChange={(e) => set("name", e.target.value)}
            />
          </Field>
          <fieldset className="protocol-selector" disabled={busy}>
            <legend>上游协议</legend>
            <div className="protocol-options">
              {Object.entries(protocolNames).map(([id, name]) => (
                <label className="checkbox" key={id}>
                  <input
                    type="checkbox"
                    checked={form.protocols.includes(id)}
                    onChange={(e) =>
                      setForm((previous) => ({
                        ...previous,
                        protocols: e.target.checked
                          ? [...previous.protocols, id]
                          : previous.protocols.filter((p) => p !== id),
                      }))
                    }
                  />
                  {name}
                </label>
              ))}
            </div>
            <small>可多选，转发时优先使用客户端的协议。</small>
          </fieldset>
          <div className="full">
            <Field label="关联账户">
              <select
                value={form.account_id || ""}
                disabled={busy}
                onChange={(e) => {
                  const id = Number(e.target.value) || null;
                  if (!row) setKeySource(id ? "upstream" : "manual");
                  setForm((previous) => ({
                    ...previous,
                    account_id: id,
                    use_proxy: row ? previous.use_proxy : accounts.find(a => a.account.id === id)?.account.use_proxy ?? false,
                    base_url:
                      accounts.find((a) => a.account.id === id)?.account
                        .base_url || previous.base_url,
                  }));
                }}
              >
                <option value="">直连供应商</option>
                {accounts.map((row) => (
                  <option key={row.account.id} value={row.account.id}>
                    {row.account.name}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <div className="full">
            <Field
              label="自定义倍率"
              hint="留空沿用上游采集值；填写后覆盖采集值，0 也有效。参考价格按此倍率估算，手动价格按录入值计费。已同步的上游专属价格需重新同步后应用新倍率。"
            >
              <input
                type="number"
                min="0"
                step="any"
                disabled={busy}
                value={form.custom_multiplier ?? ""}
                onChange={(event) =>
                  set(
                    "custom_multiplier",
                    event.target.value === "" ? null : Number(event.target.value),
                  )
                }
              />
            </Field>
          </div>
          {canGenerateKey && (
            <div className="full">
              <Field label="密钥来源">
                <select
                  value={keySource}
                  disabled={busy}
                  onChange={(event) => {
                    setKeySource(event.target.value);
                    if (event.target.value === "upstream") {
                      set("base_url", linkedAccount.base_url);
                    }
                  }}
                >
                  <option value="upstream">在上游生成新密钥</option>
                  <option value="manual">手动填写已有密钥</option>
                </select>
              </Field>
            </div>
          )}
          {createUpstream && (
            <div className="full">
              <Field
                label="上游分组"
                hint={linkedAccount.kind === "aibrickcat"
                  ? "个人 Key 需开启「Key 写权限」。积木猫只在创建时返回完整推理密钥，LedgerGate 会立即加密保存到此渠道。"
                  : "将在所选分组创建一把不限额度、不过期的密钥，并加密保存到此渠道。"}
              >
                <select
                  required
                  value={groupID}
                  disabled={busy || groupLoading}
                  onChange={(event) => setGroupID(event.target.value)}
                >
                  <option value="">
                    {groupLoading ? "正在读取上游分组…" : "选择上游分组"}
                  </option>
                  {upstreamGroups.map((group) => (
                    <option key={group.group_id} value={group.group_id}>
                      {group.group} · {multiplier(group.multiplier)}
                    </option>
                  ))}
                </select>
              </Field>
              {groupError && (
                <p className="form-error" role="alert">
                  {groupError}
                </p>
              )}
              {!groupLoading && !groupError && upstreamGroups.length === 0 && (
                <p className="field-hint">上游当前没有可用分组。</p>
              )}
              <button
                type="button"
                className="text-button"
                disabled={busy || groupLoading}
                onClick={() => setGroupReload((value) => value + 1)}
              >
                <RefreshCw size={14} />
                重新加载上游分组
              </button>
            </div>
          )}
          <div className="full">
            <Field label="API 地址" hint="支持根地址或以 /v1 结尾的地址">
              <input
                required
                type="url"
                value={form.base_url}
                readOnly={createUpstream}
                onChange={(e) => set("base_url", e.target.value)}
                placeholder="https://api.example.com/v1"
              />
            </Field>
          </div>
          {!createUpstream && (
            <div className="full">
              <Field
                label="上游 API Key"
                hint={
                  row?.has_key
                    ? "已保存，留空保留。更换地址时请重新填写。"
                    : linkedAccount?.kind === "aibrickcat"
                      ? "填写积木猫推理 API Key，或从账户的「导入渠道」选择已有密钥。"
                      : undefined
                }
              >
                <input
                  required={!row?.has_key}
                  type="password"
                  autoComplete="off"
                  value={form.api_key}
                  onChange={(e) => set("api_key", e.target.value)}
                />
              </Field>
            </div>
          )}
          <Field label="单次请求超时（秒）" hint="非流式限制完整响应时间；流式限制首个有效输出，与系统首输出超时取较小值。">
            <input
              required
              type="number"
              min="1"
              max="600"
              disabled={busy}
              value={form.timeout_seconds}
              onChange={(e) => set("timeout_seconds", Number(e.target.value))}
            />
          </Field>
          <Field label="失败冷却（秒）">
            <input
              required
              type="number"
              min="1"
              max="3600"
              disabled={busy}
              value={form.cooldown_seconds}
              onChange={(e) => set("cooldown_seconds", Number(e.target.value))}
            />
          </Field>
          <label className="checkbox full">
            <input
              type="checkbox"
              disabled={busy}
              checked={form.enabled}
              onChange={(e) => set("enabled", e.target.checked)}
            />
            启用渠道
          </label>
          <label className="checkbox full">
            <input type="checkbox" disabled={busy} checked={form.use_proxy} onChange={e => set("use_proxy", e.target.checked)} />
            使用全局代理（转发、模型同步与模型测试）
          </label>
          {row && (
            <details className="full channel-models-section" open={showModels} ref={modelsSection}>
              <summary>模型列表 · {models.length} 个{modelsDirty ? " · 待保存" : ""}</summary>
              <ChannelModelEditor models={models} disabled={busy} change={(value) => {
                setModels(value);
                setModelsDirty(true);
              }} />
            </details>
          )}
        </div>
        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}
        <div className="form-footer">
          <button
            className="secondary"
            type="button"
            disabled={busy}
            onClick={close}
          >
            取消
          </button>
          <Button
            className="primary"
            busy={busy}
            type="submit"
            disabled={
              form.protocols.length === 0 ||
              (createUpstream && (groupLoading || !!groupError || !groupID))
            }
          >
            {createUpstream ? "在上游创建并保存" : "保存渠道"}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
