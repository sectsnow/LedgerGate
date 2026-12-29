import { addCNY, cnySubtotal, yuan } from "./cny";
import { useEffect, useState, type ReactNode } from "react";
import { Activity, Boxes, CalendarDays, ChevronDown, Coins, Timer } from "lucide-react";
import { api, protocolNames, type RequestRecordDistribution, type RequestRecordStats } from "./api";
import { compact } from "./WorkspaceStats";
import RequestTrend from "./RequestTrend";
import { requestRecordDatePresets, requestRecordDistributionRows, requestRecordGranularity, requestRecordRangeParams, requestRecordTrendPoints, type RequestRecordDateRange } from "./requestRecordSummaryData";

const beijingDate = new Intl.DateTimeFormat("en-CA", { timeZone: "Asia/Shanghai" });
type Granularity = "hour" | "day";
type Distribution = RequestRecordDistribution;

const colors = ["#3b82f6", "#10b981", "#f59e0b", "#ef4444", "#8b5cf6", "#ec4899", "#14b8a6", "#f97316", "#6366f1", "#84cc16", "#06b6d4", "#a855f7"];

function SummaryStat({ label, value, note, icon, tone }: { label: string; value: ReactNode; note?: string; icon: ReactNode; tone: "traffic" | "usage" | "cost" | "duration" }) {
  return <div className="stat-card request-summary-stat" data-tone={tone}>
    <span className="request-summary-stat-icon" aria-hidden="true">{icon}</span>
    <div className="request-summary-stat-copy"><span>{label}</span><strong>{value}</strong>{note && <small>{note}</small>}</div>
  </div>;
}

function Donut({ values, label }: { values: number[]; label: string }) {
  const total = values.reduce((sum, value) => sum + value, 0);
  let cursor = 0;
  const background = total
    ? `conic-gradient(${values.map((value, index) => {
      const start = cursor;
      cursor += value / total * 100;
      return `${colors[index % colors.length]} ${start}% ${cursor}%`;
    }).join(", ")})`
    : "var(--surface-alt)";
  return <div className="request-donut" role="img" aria-label={`${label} ${total.toLocaleString("zh-CN")}`} style={{ background }} />;
}

function DistributionCard({ title, dimension, items, loading, note }: { title: string; dimension: string; items: Distribution[]; loading: boolean; note?: string }) {
  const [metric, setMetric] = useState<"tokens" | "cost" | "cny">("tokens");
  const rows = requestRecordDistributionRows(items, metric);
  const metricValue = (item: Distribution) => metric === "tokens" ? item.tokens : metric === "cny" ? item.cny_micros ?? 0 : item.cost_micros;
  return <section className="panel request-summary-card">
    <div className="request-summary-card-heading">
      <h2>{title}</h2>
      <div className="balance-period" role="group" aria-label={`${title}统计指标`}>
        <button type="button" aria-pressed={metric === "tokens"} onClick={() => setMetric("tokens")}>Token</button>
        <button type="button" aria-pressed={metric === "cost"} onClick={() => setMetric("cost")}>美元</button>
        <button type="button" aria-pressed={metric === "cny"} onClick={() => setMetric("cny")}>人民币</button>
      </div>
    </div>
    {note && <p className="field-hint">{note}</p>}
    {rows.length ? <div className="request-distribution-layout">
      <Donut values={rows.map(metricValue)} label={`${title} · ${metric === "cost" ? "美元" : metric === "cny" ? "人民币" : "Token"}`} />
      <div className="request-distribution-table">
        <table aria-label={title}>
          <thead><tr><th scope="col">{dimension}</th><th scope="col">请求</th><th scope="col">Token</th><th scope="col">费用</th></tr></thead>
          <tbody>{rows.map((item, index) => <tr key={item.id}>
            <td title={item.name}><i style={{ background: colors[index % colors.length] }} aria-hidden="true" />{item.name}</td>
            <td>{item.requests.toLocaleString("zh-CN")}</td>
            <td title={item.tokens.toLocaleString("zh-CN")}>{compact(item.tokens)}</td>
            <td title={metric === "cny" ? cnySubtotal(item, item.requests) : `${item.cost_unknown_requests.toLocaleString("zh-CN")} 次费用未知${item.cost_partial_requests ? `，${item.cost_partial_requests.toLocaleString("zh-CN")} 次仅计已知费用` : ""}`}>
              {metric === "cny" ? <>{yuan((item.cny_micros ?? 0) / 1e6)}{(item.cny_known !== item.requests || !!item.cny_partial) && <small className="table-sub">部分</small>}</> : item.cost_unknown_requests >= item.requests ? "—" : `$${(item.cost_micros / 1e6).toFixed(4)}`}
            </td>
          </tr>)}</tbody>
        </table>
      </div>
    </div> : <p className="request-distribution-empty" role="status">{loading ? "正在读取…" : "暂无数据"}</p>}
  </section>;
}

export default function RequestRecordSummary({ revision, range, onRangeChange }: { revision: number; range: RequestRecordDateRange; onRangeChange: (range: RequestRecordDateRange) => void }) {
  const today = beijingDate.format(new Date());
  const presets = requestRecordDatePresets(new Date());
  const [draft, setDraft] = useState({ start: range.start || today, end: range.end || today });
  const [rangeLabel, setRangeLabel] = useState("近24小时");
  const [granularity, setGranularity] = useState<Granularity>("hour");
  const supportsHourly = requestRecordGranularity(range) === "hour";
  const displayedRange = rangeLabel === "自定义日期" ? `${range.start} - ${range.end}` : rangeLabel;
  const [stats, setStats] = useState<RequestRecordStats | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError("");
    const params = new URLSearchParams({ ...requestRecordRangeParams(range), granularity });
    api<RequestRecordStats>(`/request-record-stats?${params}`, "GET", undefined, controller.signal)
      .then(value => { if (!controller.signal.aborted) { setStats(value); setError(""); } })
      .catch(reason => { if (!controller.signal.aborted) { setStats(null); setError((reason as Error).message); } })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [range, granularity, revision]);

  const totals = stats?.series.reduce((sum, point) => ({
    ...addCNY(sum, point),
    requests: sum.requests + point.requests,
    errors: sum.errors + point.errors,
    inputTokens: sum.inputTokens + point.input_tokens,
    outputTokens: sum.outputTokens + point.output_tokens,
    costMicros: sum.costMicros + point.cost_micros,
    unknownCosts: sum.unknownCosts + point.cost_unknown_requests,
    partialCosts: sum.partialCosts + point.cost_partial_requests,
    durationMS: sum.durationMS + point.duration_ms,
  }), { cny_micros: 0, cny_known: 0, cny_partial: 0, requests: 0, errors: 0, inputTokens: 0, outputTokens: 0, costMicros: 0, unknownCosts: 0, partialCosts: 0, durationMS: 0 });
  const totalTokens = (totals?.inputTokens ?? 0) + (totals?.outputTokens ?? 0);
  const averageDuration = totals?.requests ? totals.durationMS / totals.requests : 0;
  const cost = totals && totals.requests > 0 && totals.unknownCosts >= totals.requests ? "—" : `$${((totals?.costMicros ?? 0) / 1e6).toFixed(4)}`;
  const costNote = !totals ? error ? "读取失败" : "读取中" : [totals.unknownCosts ? `${compact(totals.unknownCosts)} 次费用未知` : "", totals.partialCosts ? `${compact(totals.partialCosts)} 次仅计已知费用` : ""].filter(Boolean).join(" · ") || "按已记录用量估算";
  const points = stats ? requestRecordTrendPoints(stats) : [];
  const protocols = (stats?.protocols ?? []).map(item => ({ ...item, name: protocolNames[item.id] || item.name || "未知协议" }));

  function applyRange(next: { start: string; end: string }, label: string) {
    setDraft({ start: next.start || today, end: next.end || today });
    onRangeChange(next);
    setRangeLabel(label);
    setGranularity(requestRecordGranularity(next));
    setStats(null);
  }

  return <section className="request-summary" aria-busy={loading}>
    <div className="stats-grid request-summary-stats">
      <SummaryStat label="总请求数" value={totals ? totals.requests.toLocaleString("zh-CN") : "—"} note={totals ? `${compact(totals.errors)} 次失败／取消` : undefined} icon={<Activity size={20} />} tone="traffic" />
      <SummaryStat label="总 Token" value={totals ? compact(totalTokens) : "—"} note={totals ? `输入 ${compact(totals.inputTokens)} · 输出 ${compact(totals.outputTokens)}` : undefined} icon={<Boxes size={20} />} tone="usage" />
      <SummaryStat label="费用估算" value={totals ? cost : "—"} note={[totals && cnySubtotal(totals, totals.requests), costNote].filter(Boolean).join(" · ")} icon={<Coins size={20} />} tone="cost" />
      <SummaryStat label="平均耗时" value={totals?.requests ? averageDuration < 1000 ? `${averageDuration.toFixed(0)} ms` : `${(averageDuration / 1000).toFixed(2)} s` : "—"} icon={<Timer size={20} />} tone="duration" />
    </div>
    <div className="request-summary-content">
      <form className="panel request-summary-controls" aria-label="汇总时段" onSubmit={event => {
        event.preventDefault();
        applyRange(draft, "自定义日期");
        event.currentTarget.querySelector("details")?.removeAttribute("open");
      }}>
        <div className="request-summary-dates" role="group" aria-label="时间范围，北京时间">
          <span>时间范围：</span>
          <details className="request-range-picker">
            <summary className="secondary request-range-trigger"><CalendarDays size={15} aria-hidden="true" />{displayedRange}<ChevronDown size={14} aria-hidden="true" /></summary>
            <div className="request-range-menu">
              <div className="request-range-presets" aria-label="快捷时间范围">
                {presets.map(({ label, range: presetRange }) => <button key={label} type="button" aria-pressed={rangeLabel === label} onClick={event => {
                  applyRange(presetRange, label);
                  event.currentTarget.closest("details")?.removeAttribute("open");
                }}>{label}</button>)}
              </div>
              <div className="request-range-divider" />
              <div className="request-date-inputs">
                <label>开始<input aria-label="开始日期" type="date" required max={draft.end || today} value={draft.start} onChange={event => setDraft({ ...draft, start: event.target.value })} /></label>
                <span aria-hidden="true">至</span>
                <label>结束<input aria-label="结束日期" type="date" required min={draft.start} max={today} value={draft.end} onChange={event => setDraft({ ...draft, end: event.target.value })} /></label>
              </div>
              <button className="primary" type="submit">应用日期</button>
            </div>
          </details>
        </div>
        <label className="request-summary-granularity">统计粒度：
          <select value={granularity} onChange={event => setGranularity(event.target.value as Granularity)}>
            <option value="hour" disabled={!supportsHourly}>小时</option>
            <option value="day">天</option>
          </select>
        </label>
      </form>
      {error && <p className="form-error request-summary-error" role="alert">汇总加载失败：{error}</p>}
      {stats?.data_warning && <p className="field-hint request-summary-error" role="status">{stats.data_warning}</p>}
      <div className="request-summary-charts">
        <DistributionCard title="模型分布" dimension="模型" items={stats?.models ?? []} loading={loading} />
        <DistributionCard title="渠道分布" dimension="渠道" items={stats?.channels ?? []} loading={loading} />
        <DistributionCard title="接入协议分布" dimension="协议" items={protocols} loading={loading} note={stats ? `基于近 ${stats.protocols_retention_days} 天内最多 ${stats.protocols_limit.toLocaleString("zh-CN")} 条请求摘要，较长日期范围可能不完整。` : undefined} />
        <section className="panel request-summary-card request-summary-trend">
          <div className="request-summary-card-heading"><h2>用量趋势</h2></div>
          <RequestTrend points={points} initialMetric="tokens" />
        </section>
      </div>
    </div>
  </section>;
}
