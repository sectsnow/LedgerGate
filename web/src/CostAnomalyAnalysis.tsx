import { useEffect, useState } from "react";
import { api } from "./api";
import ChannelTrends, { type ChannelReport } from "./ChannelTrends";

type Row = {
  known_costs: number; recent_known_costs: number; spike: boolean;
  name: string; requests: number; cost_micros: number; recent_cost_micros: number;
  cost_change_percent: number | null; unknown_costs: number; unknown_percent: number;
  cache_read_tokens: number; cache_savings_micros: number; cache_savings_known: number;
  cache_savings_unknown: number; retried_requests: number; retry_cost_micros: number;
  retry_cost_known: number; retry_cost_unknown: number;
};
type Report = ChannelReport & { sampled_requests: number; dimensions: Record<string, Row[]> };
const labels: Record<string, string> = { account: "账户", channel: "渠道", model: "模型", key: "Key" };
const usd = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD", maximumFractionDigits: 6 });
const dollars = (micros: number) => usd.format(micros / 1e6);

export default function CostAnomalyAnalysis({ revision }: { revision: object }) {
  const [report, setReport] = useState<Report | null>(null);
  const [dimension, setDimension] = useState("channel");
  const [error, setError] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    setError("");
    api<Report>("/request-analysis?days=7", "GET", undefined, controller.signal)
      .then(value => { if (!controller.signal.aborted) setReport(value); }).catch(e => { if (!controller.signal.aborted) setError(e.message); });
    return () => controller.abort();
  }, [revision]);

  const rows = report?.dimensions[dimension] ?? [];
  return <section className="panel cost-anomaly-analysis">
    <div className="panel-heading"><div><h2>费用异常与渠道质量</h2><p>近 {report?.coverage_days ?? 7} 天摘要样本 · {report?.sampled_requests ?? 0} 条</p></div></div>
    {error ? <p className="form-error" role="alert">{error}</p> : !report ? <p role="status">正在读取费用与渠道摘要…</p> : <>
      {report.data_warning && <p className="field-hint" role="status">{report.data_warning}</p>}
      <div className="balance-period" role="group" aria-label="费用异常分组">
        {Object.keys(labels).map(key => <button key={key} aria-pressed={dimension === key} onClick={() => setDimension(key)}>{labels[key]}</button>)}
      </div>
      <p className="field-hint">近 24 小时费用比此前日均值上涨至少 50% 时标记突增。两个区间各需至少 3 条记录，且费用完整。{report.truncated ? "摘要达到读取上限，本次不计算突增基线。" : ""}</p>
      <div className="table-scroll"><table><thead><tr><th>{labels[dimension]}</th><th>费用变化</th><th>近 24 小时已知费用</th><th>周期费用估算</th><th>含未知费用的请求</th><th>缓存节省</th><th>缓存读取 Token</th><th>重试／费用覆盖</th></tr></thead>
        <tbody>{rows.map(row => <tr key={row.name}>
          <td>{row.name || "未记录"}<small className="table-sub">{row.requests.toLocaleString()} 次请求</small></td>
          <td>{report.truncated || row.cost_change_percent == null ? "基线不足" : <>{row.spike && <strong>突增 · </strong>}{row.cost_change_percent >= 0 ? "+" : ""}{row.cost_change_percent.toFixed(1)}%</>}</td>
          <td>{row.recent_known_costs ? dollars(row.recent_cost_micros) : "—"}</td>
          <td>{row.known_costs ? dollars(row.cost_micros) : "未知"}
            {row.unknown_costs > 0 && row.known_costs > 0 && <small className="table-sub">部分核算</small>}
          </td>
          <td>{row.unknown_percent.toFixed(1)}% · {row.unknown_costs}/{row.requests}</td>
          <td>{row.cache_savings_known ? dollars(row.cache_savings_micros) : "未知"}<small className="table-sub">已估 {row.cache_savings_known} · 未知 {row.cache_savings_unknown}</small></td>
          <td>{row.cache_read_tokens.toLocaleString()}</td>
          <td>{!row.retried_requests ? "无重试" : <>
            {row.retried_requests} 次 · {row.retry_cost_known ? dollars(row.retry_cost_micros) : row.retry_cost_unknown ? "未知" : "—"}
            <small className="table-sub">已计 {row.retry_cost_known} · 未知 {row.retry_cost_unknown}</small>
          </>}</td>
        </tr>)}{rows.length === 0 && <tr><td colSpan={8}>当前周期没有摘要样本</td></tr>}</tbody>
      </table></div>
      <div className="analysis-channel-trends"><h3>渠道质量趋势</h3><p className="field-hint">P95 仅包含已记录首字延迟的尝试。取消单列，分时按北京时间。</p>
        <ChannelTrends channels={report.channels} />
        <div className="analysis-hourly-details">{report.channels.map(ch => <details key={ch.channel_id}><summary>{ch.name || `渠道 #${ch.channel_id}`} · 查看 24 小时分布</summary><div className="table-scroll"><table><thead><tr><th>北京时间</th>{Array.from({ length: 24 }, (_, hour) => <th key={hour}>{String(hour).padStart(2, "0")}:00</th>)}</tr></thead><tbody>
          <tr><th>尝试</th>{ch.hourly_attempts.map((count, hour) => <td key={hour}>{count}</td>)}</tr><tr><th>失败</th>{ch.hourly_failures.map((count, hour) => <td key={hour}>{count}</td>)}</tr>
        </tbody></table></div></details>)}</div>
      </div><p className="field-hint">{report.coverage}</p>
    </>}
  </section>;
}
