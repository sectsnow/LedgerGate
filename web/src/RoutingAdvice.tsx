import { useEffect, useState, type ComponentType, type ReactNode } from "react";
import { api, channelEnabled, type AttemptQuality, type ChannelRow, type Group, type GroupRuntime, type Route } from "./api";
import { recommendRouteOrder } from "./qualityAdvice";
import ChannelTrends, { type ChannelReport } from "./ChannelTrends";
import { saveRouteOrder } from "./useRouteOrder";

type DialogComponent = ComponentType<{ title: string; children: ReactNode; close: () => void }>;
const day = (utcMs: number) => new Date(utcMs + 8 * 3600000).toISOString().slice(0, 10);

export default function RoutingAdvice({ group, channels, runtime, disabled, dialog: Dialog, refresh }: { group: Group; channels: ChannelRow[]; runtime?: GroupRuntime; disabled: boolean; dialog: DialogComponent; refresh: () => Promise<void> }) {
  const [open, setOpen] = useState(false);
  const [rows, setRows] = useState<AttemptQuality[] | null>(null);
  const [trend, setTrend] = useState<ChannelReport | null>(null);
  const [trendError, setTrendError] = useState("");
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController(), now = Date.now();
    api<{ items: AttemptQuality[] }>(`/request-attempt-quality?group_id=${group.id}&start=${day(now-6*86400000)}&end=${day(now)}`, "GET", undefined, controller.signal)
      .then(result => { if (!controller.signal.aborted) setRows(result.items); })
      .catch(error => { if (!controller.signal.aborted) setError((error as Error).message); });
    api<ChannelReport>(`/request-analysis?days=7&model=${encodeURIComponent(group.name)}`, "GET", undefined, controller.signal)
      .then(result => { if (!controller.signal.aborted) setTrend(result); })
      .catch(error => { if (!controller.signal.aborted) setTrendError((error as Error).message); });
    return () => controller.abort();
  }, [open, group.id, group.name]);
  const channelFor = (route: Route) => channels.find(row => row.channel.id === route.channel_id);
  const eligible = rows?.filter(row => {
    const route = group.routes.find(route => route.channel_id === row.channel_id && route.model === row.upstream_model);
    if (!route) return false;
    const state = runtime?.routes.find(state => state.route_id === route.id)?.state;
    const channel = channelFor(route);
    return channelEnabled(channel) && !(Date.parse(channel?.cooldown_until ?? "") > Date.now()) && (!state || state === "available" || state === "current");
  });
  const proposal = eligible && recommendRouteOrder(group.routes, eligible);
  const changed = proposal?.routes.some((route, index) => route.id !== group.routes[index].id);
  async function apply() {
    if (!proposal || !changed || saved || busy || group.strategy !== "priority") return;
    setBusy(true); setError("");
    try {
      await saveRouteOrder(group, proposal.routes);
      setSaved(true); setMessage("已应用推荐顺序");
      try { await refresh(); } catch { setError("路由顺序已保存，页面刷新失败。请手动刷新查看。"); }
    } catch (error) { setError((error as Error).message); }
    finally { setBusy(false); }
  }
  return <>
    <button className="secondary" type="button" disabled={disabled} onClick={() => { setRows(null); setTrend(null); setTrendError(""); setError(""); setMessage(""); setSaved(false); setOpen(true); }}>路由建议</button>
    {open && <Dialog title={`${group.name} · 优先级路由建议`} close={() => { if (!busy) setOpen(false); }}>
      <p className="field-hint">近 7 天，按同一统一模型的实际尝试比较。至少 20 个已完成或失败的样本才参与排序。</p>
      {error && <p className="form-error" role="alert">{error}</p>}
      {message && <p role="status">{message}</p>}
      {trend?.data_warning && <p className="field-hint" role="status">{trend.data_warning}</p>}
      {trendError && <p className="field-hint">渠道趋势暂不可用：{trendError}。路由建议仍基于请求质量统计。</p>}
      {trend && <div className="routing-quality-trend">
        <h3>近 {trend.coverage_days} 天渠道质量样本</h3>
        <ChannelTrends channels={trend.channels.filter(ch => group.routes.some(route => route.channel_id === ch.channel_id))} />
        <p className="field-hint">{trend.truncated ? "摘要达到读取上限。" : ""}当前模型的保留摘要，最多 5000 条。高峰时段按北京时间计算。</p>
      </div>}
      {rows == null ? !error && <p role="status">正在读取渠道尝试…</p> : proposal ? <>
        <ol>{proposal.routes.map((route, index) => <li key={route.id}>{channelFor(route)?.channel.name ?? `渠道 #${route.channel_id}`} · {route.model}{route.id !== group.routes[index]?.id && <small className="table-sub">当前第 {group.routes.findIndex(current => current.id === route.id) + 1} 位</small>}</li>)}</ol>
        <p className="field-hint">依次比较成功率、平均首字和缓存命中率。{proposal.compareCost ? "最后比较同等用量下的每次费用。" : "费用覆盖率或用量差异使本次费用无法直接比较。"}{!changed && "当前顺序已符合建议。"}</p>
      </> : <p role="status">至少需要两条样本充足的可用路由。</p>}
      <div className="form-footer"><button className="secondary" disabled={busy} type="button" onClick={() => setOpen(false)}>{saved ? "关闭" : "取消"}</button>{changed && !saved && <button className="primary" type="button" disabled={busy || disabled} onClick={() => void apply()}>{busy ? "正在保存…" : "确认应用顺序"}</button>}</div>
    </Dialog>}
  </>;
}
