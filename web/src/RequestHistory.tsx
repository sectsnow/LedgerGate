import { requestYuan, yuan } from "./cny.ts";
import { useEffect, useId, useLayoutEffect, useRef, useState, type ComponentType, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Archive, Database, DatabaseZap, Download, FileText, Gauge, Inbox, Info, RefreshCw, RotateCcw, ShieldAlert, Timer, Zap } from "lucide-react";
import { api, protocolNames, type ChannelRow, type RequestDetail, type RequestFilterOptions, type RequestLog, type RequestListResult } from "./api";
import RequestMetrics, { CostDetails, RequestStatusBadge } from "./RequestMetrics";
import JsonBody from "./JsonBody";
import RequestFilterSelect from "./RequestFilterSelect";
import { attemptStatusLabel, requestEndLabel } from "./requestEnd";
import CopyButton from "./CopyButton";
import GatewayRejections from "./GatewayRejections";
import { Badge, Pagination, ProtocolBadge, SearchInput } from "./WorkspaceControls";
import RequestIPLocation, { RequestIPLocations, RequestIPLookupToolbar, RequestIPLookupError } from "./RequestIPLocation";
import RequestRecordSummary from "./RequestRecordSummary";
import { averageOutputTPS, requestTiming } from "./requestTiming";
import { formatChannelLabel } from "./workspaceFormat";
import { requestRecordInitialRange, requestRecordRangeParams, type RequestRecordDateRange } from "./requestRecordSummaryData";
import { emptyRequestHistoryFilters, nextHistorySnapshot, requestHistoryParams, requestHistoryPolling, requestPageSize, type HistorySnapshot, type RequestHistoryFilters } from "./requestHistoryFilters";
import { requestCostTooltip, requestRecordTooltipPosition, requestTokenTooltip, requestUsage } from "./requestRecordTooltip";

type DialogComponent = ComponentType<{ title: string; children: ReactNode; close: () => void }>;
const active = (row: RequestLog) => row.state === "running" || row.state === "streaming";
const seconds = (ms: number) => `${(ms / 1000).toFixed(2)}s`;
const count = (value: number | undefined) => (value || 0).toLocaleString("zh-CN");
const requestColumns = ["时间／请求 ID", "模型", "密钥／渠道", "端点／请求", "Token", "费用", "延迟", "IP 地址"];
const date = new Intl.DateTimeFormat("zh-CN", { timeZone: "Asia/Shanghai", year: "numeric", month: "2-digit", day: "2-digit" });
const clock = new Intl.DateTimeFormat("zh-CN", { timeZone: "Asia/Shanghai", hourCycle: "h23", hour: "2-digit", minute: "2-digit", second: "2-digit" });
const emptyRequestFilterOptions: RequestFilterOptions = { search: [], keys: [], models: [], channels: [] };

function Detail({ id, summaryOnly = false, dialog: Dialog, close }: { id: number; summaryOnly?: boolean; dialog: DialogComponent; close: () => void }) {
  const [value, setValue] = useState<RequestDetail | null>(null);
  const [error, setError] = useState("");
  const [expired, setExpired] = useState(false);
  useEffect(() => {
    let stopped = false;
    let terminal = false;
    let pending = false;
    async function load() {
      if (pending || terminal) return;
      pending = true;
      try {
        const next = await api<RequestDetail>(`/${summaryOnly ? "request-summaries" : "requests"}/${id}`);
        if (!stopped) { setValue(next); setError(""); terminal = !active(next.request); }
      } catch (error) {
        if (!stopped) {
          if (error instanceof Error && "status" in error && error.status === 404) {
            terminal = true; setExpired(true); setError("");
          } else { setError((error as Error).message); }
        }
      }
      finally { pending = false; }
    }
    void load();
    const timer = setInterval(() => { if (!document.hidden) void load(); }, 2000);
    return () => { stopped = true; clearInterval(timer); };
  }, [id, summaryOnly]);
  const row = value?.request;
  const payload = value?.detail;
  function download() {
    if (!value) return;
    try {
      const body = JSON.stringify({ exported_at: new Date().toISOString(), source_unavailable: expired, note: "本文件为已获取的脱敏数据；summary_only=true 表示持久化摘要，不含正文。内存详情的请求与响应各最多 256 KiB，进行中请求为导出时快照。", request: value.request, detail: value.detail }, null, 2);
      const url = URL.createObjectURL(new Blob([body], { type: "application/json;charset=utf-8" }));
      const link = document.createElement("a");
      link.href = url; link.download = `ledgergate-${value.request.request_id.replace(/[^a-zA-Z0-9_-]/g, "_") || value.request.id}.json`;
      document.body.appendChild(link);
      try { link.click(); } finally { link.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000); }
    } catch (error) { setError((error as Error).message); }
  }
  return <Dialog title={summaryOnly ? "历史请求摘要" : "请求详情"} close={close}>
    <div className="request-detail">
      <RequestIPLookupError />
      {error && <p className="form-error" role="alert">{error}</p>}
      {expired && <p className="field-hint" role="status">请求已移出内存缓存或服务已重启，已停止自动刷新。{row && "以下保留最后读取的快照，无法确认此后的请求结果。"}</p>}
      {!row ? !error && !expired && <p role="status">正在读取请求详情…</p> : <>
        <div className="request-detail-tools">
          <div className="request-detail-id"><span>请求编号：<code>{row.request_id}</code></span><CopyButton text={row.request_id} label="复制请求 ID" /></div>
          <button className="secondary" type="button" onClick={download}><Download size={15} aria-hidden="true" />{expired ? "导出已读取快照" : "导出脱敏详情"}</button>
        </div>
        <RequestMetrics row={row} detail />
        {payload?.attempts.length ? <section className="request-attempts"><h3>上游尝试</h3><ol>{payload.attempts.map((attempt, index) => <li key={index}>
          <div><strong>{attempt.channel_name || `渠道 #${attempt.channel_id}`}</strong><code className="model-identifier">{attempt.model}</code><ProtocolBadge protocol={attempt.protocol} /></div>
          <div className="request-attempt-result">
            {attempt.status > 0 ? <Badge status={attempt.status === 429 ? "limited" : attempt.status >= 400 ? "failed" : "ok"}>
              {attemptStatusLabel(attempt.status, attempt.upstream_status)}
            </Badge> : <span>{attemptStatusLabel(attempt.status, attempt.upstream_status)}</span>}
            {attempt.status > 0 && <span>{seconds(attempt.duration_ms)}</span>}
          </div>
          {row.metrics_version >= 3 && attempt.status > 0 && <small>费用估算 {attempt.cost_micros == null ? "未知" : <span className="financial-number">${(attempt.cost_micros/1e6).toFixed(6)}{requestYuan(attempt)}</span>}{attempt.cny_rate != null && ` · 1 站内美元 ≈ ${yuan(attempt.cny_rate)}${attempt.cny_stale ? "（旧比例）" : ""}`}{attempt.first_token_ms != null && ` · 首字 ${seconds(attempt.first_token_ms)}`}</small>}
          {attempt.upstream_request_id && <div className="request-detail-id field-hint"><span>上游请求 ID：<code>{attempt.upstream_request_id}</code></span><CopyButton text={attempt.upstream_request_id} label={`复制第 ${index + 1} 次上游请求 ID`} /></div>}
          {attempt.error && <p className="form-error">{attempt.error}</p>}
          {attempt.upstream_error_code && <small>上游错误码 {attempt.upstream_error_code}</small>}
          {attempt.reason && <p className="field-hint">{attempt.reason}</p>}
          {attempt.finish_reason && <p className="field-hint">上游结束原因：{requestEndLabel(attempt.finish_reason, attempt.incomplete_reason)}</p>}
        </li>)}</ol></section> : null}
        {!payload?.available ? <p className="field-hint">{summaryOnly ? "此处仅保留请求摘要与固定诊断分类，不保存正文或上游错误原文。" : "本次请求未记录正文。"}</p> : <>
          {active(row) && !expired && <p className="field-hint" role="status">请求正在进行，每 2 秒更新。Token 和费用以实际返回的用量为准。</p>}
          <div className="request-body-columns">
            <JsonBody title="请求内容" text={payload.request_body} truncated={payload.request_truncated} placeholder="请求体尚未读取或未通过校验。" />
            <JsonBody title="响应内容" text={payload.response_body} truncated={payload.response_truncated} stream={row.stream} placeholder={active(row) ? "等待上游响应…" : "未收到响应内容。"} />
          </div>
          {(payload.request_truncated || payload.response_truncated) && <p className="field-hint">请求、响应各保留最多 256 KiB 预览，不影响实际转发内容。</p>}
        </>}
      </>}
    </div>
  </Dialog>;
}

function RequestList({ rows, channels, dialog, summaryOnly, loading }: { rows: RequestLog[]; channels: ChannelRow[]; dialog: DialogComponent; summaryOnly: boolean; loading: boolean }) {
  const Dialog = dialog;
  const [selected, setSelected] = useState<number | null>(null);
  const [metricDetail, setMetricDetail] = useState<{ row: RequestLog; kind: "tokens" | "cost" } | null>(null);
  const [hoverDetail, setHoverDetail] = useState<{ row: RequestLog; kind: "tokens" | "cost"; anchor: HTMLButtonElement } | null>(null);
  const hoverDetailId = useId();
  const rowsByID = new Map(rows.map(row => [row.id, row] as const));
  const channelsByID = new Map(channels.map(item => [item.channel.id, item.channel.name] as const));
  const currentRow = (row: RequestLog) => rowsByID.get(row.id) ?? row;
  const metricRow = metricDetail && currentRow(metricDetail.row);
  return <>
    {rows.length ? <div className="table-scroll" role="region" aria-label="请求明细表" tabIndex={0}>
      <table className="request-table"><thead><tr>
        {requestColumns.map(label => <th key={label} scope="col">{label}</th>)}
      </tr></thead><tbody>
        {rows.map(row => {
          const pending = active(row);
          const usage = requestUsage(row);
          const channelName = row.channel_name || channelsByID.get(row.channel_id) || (row.channel_id ? `渠道 #${row.channel_id}` : "未选择渠道");
          const channel = formatChannelLabel(channelName, row.account_name);
          const keyName = row.key_name || (row.key_id ? `密钥 #${row.key_id}` : "未记录");
          const first = requestTiming(row).firstWordMS;
          const outputTPS = averageOutputTPS(usage.output, row.duration_ms);
          const cacheHitRate = usage.hit;
          const protocol = protocolNames[row.protocol] || row.protocol || "未知协议";
          const upstreamProtocol = protocolNames[row.upstream_protocol] || row.upstream_protocol || "未记录";
          const started = row.started_at || row.created_at;
          const timestamp = new Date(started);
          return <tr key={row.id}>
            <td data-label="时间／请求 ID">
              <div className="request-table-cell-content">
                <time dateTime={started}>{date.format(timestamp)}<span className="table-sub">{clock.format(timestamp)}</span></time>
                <div className="request-id-cell">
                  <button className="request-id-button" type="button" title={row.request_id} aria-label={`查看请求 ${row.request_id}`} onClick={() => setSelected(row.id)}>{row.request_id}</button>
                  <CopyButton text={row.request_id} label="复制" />
                </div>
              </div>
            </td>
            <td data-label="模型">
              <div className="request-table-cell-content">
                <strong className={`request-cell-label${row.model ? " model-identifier" : ""}`} title={row.model}>{row.model || "未指定模型"}</strong>
                {row.upstream_model && row.upstream_model !== row.model && <span className="table-sub request-upstream-model" title={row.upstream_model}>上游 {row.upstream_model}</span>}
              </div>
            </td>
            <td data-label="密钥／渠道">
              <div className="request-table-cell-content">
                <div className="request-key-line">
                  <span className="request-cell-label" title={keyName}>{keyName}</span>
                  <RequestStatusBadge row={row} showCode />
                </div>
                <span className="table-sub request-channel-label" title={channel}>{channel}</span>
              </div>
            </td>
            <td data-label="端点／请求">
              <div className="request-table-cell-content">
                <span className="request-cell-label" title={`${protocol} → ${upstreamProtocol}`}>{protocol}</span>
                {row.upstream_protocol && row.upstream_protocol !== row.protocol && <span className="table-sub" title={upstreamProtocol}>上游 {upstreamProtocol}</span>}
                <div className="request-type-pair">
                  <span className={`request-type-badge${row.stream ? " is-stream" : ""}`}>{row.stream ? "流式" : "非流式"}</span>
                </div>
              </div>
            </td>
            <td data-label="Token">
              <div className="request-table-cell-content">
                <div className="request-token-cell">
                  <div className="request-token-topline">
                    {usage.input != null || usage.output != null || usage.cacheWrite != null ? <>
                      <div className="request-token-pair">
                        <span><b aria-hidden="true">↓</b>{usage.input == null ? usage.missing : count(usage.input)}</span>
                        <span className="request-token-output">
                          <span><b aria-hidden="true">↑</b>{usage.output == null ? usage.missing : count(usage.output)}</span>
                          {row.cache_write_tokens > 0 && <span className="request-cache-token request-cache-write" role="img" aria-label={`缓存写入 ${count(row.cache_write_tokens)}`}>
                            <DatabaseZap size={14} aria-hidden="true" />{count(row.cache_write_tokens)}
                          </span>}
                        </span>
                      </div>
                    </> : <div className="request-token-unavailable">
                      <span>{usage.missing}</span>
                    </div>}
                    <MetricInfoButton row={row} kind="tokens" tooltipId={hoverDetailId} active={hoverDetail?.anchor.id === `request-tokens-${row.id}`} onShow={anchor => setHoverDetail({ row, kind: "tokens", anchor })} onHide={anchor => setHoverDetail(current => current?.anchor === anchor ? null : current)} onClick={() => setMetricDetail({ row, kind: "tokens" })} />
                  </div>
                  {usage.cacheRead != null && <>
                    {row.cache_read_tokens > 0 && <span className="request-cache-token request-cache-read" role="img" aria-label={`缓存读取 ${count(row.cache_read_tokens)}`}>
                      <Database size={14} aria-hidden="true" />{count(row.cache_read_tokens)}
                    </span>}
                    {cacheHitRate != null && <span className="table-sub request-cache-rate">缓存命中率 {cacheHitRate.toFixed(2)}%</span>}
                  </>}
                </div>
              </div>
            </td>
            <td data-label="费用">
              <div className="request-table-cell-content">
                <div className="request-cost-line">
                  <div className="request-cost-value">
                    <span>{pending ? "等待核算" : row.cost_status === "unknown" ? "未知" : <><span className="financial-number">${(row.cost_micros / 1e6).toFixed(6)}</span>{row.cny_micros != null && <small className="table-sub">{requestYuan(row)}</small>}</>}</span>
                  </div>
                  <MetricInfoButton row={row} kind="cost" tooltipId={hoverDetailId} active={hoverDetail?.anchor.id === `request-cost-${row.id}`} onShow={anchor => setHoverDetail({ row, kind: "cost", anchor })} onHide={anchor => setHoverDetail(current => current?.anchor === anchor ? null : current)} onClick={() => setMetricDetail({ row, kind: "cost" })} />
                </div>
                {!pending && row.cost_status === "partial" && <span className="table-sub">已知小计</span>}
              </div>
            </td>
            <td data-label="延迟">
              <div className="request-table-cell-content request-latency-cell">
                <span className="request-latency-first" title="首字"><Zap size={13} aria-hidden="true" /><small>首字</small><strong>{first != null ? seconds(first) : !row.stream ? "—" : pending ? "等待" : "未记录"}</strong></span>
                <span className="request-latency-total" title="总耗时"><Timer size={13} aria-hidden="true" /><small>总耗时</small><strong>{seconds(row.duration_ms)}</strong></span>
                <span className="request-latency-rate" title="平均输出 TPS"><Gauge size={13} aria-hidden="true" /><small>TPS</small><strong>{outputTPS == null ? "—" : `${outputTPS.toFixed(1)} t/s`}</strong></span>
              </div>
            </td>
            <td data-label="IP 地址">
              <div className="request-table-cell-content request-ip-cell">
                <RequestIPLocation ip={row.client_ip} compact />
              </div>
            </td>
          </tr>;
        })}
      </tbody></table>
    </div> : <div className="request-table-empty" role="status"><Inbox size={48} aria-hidden="true" /><p>{loading ? "正在读取请求记录…" : "暂无匹配的请求记录"}</p></div>}
    {hoverDetail && <RequestMetricTooltip id={hoverDetailId} row={currentRow(hoverDetail.row)} kind={hoverDetail.kind} anchor={hoverDetail.anchor} />}
    {selected !== null && <Detail key={`${summaryOnly}-${selected}`} id={selected} summaryOnly={summaryOnly} dialog={dialog} close={() => setSelected(null)} />}
    {metricDetail && metricRow && <Dialog title={metricDetail.kind === "tokens" ? "Token 用量明细" : "费用明细"} close={() => setMetricDetail(null)}>
      {metricDetail.kind === "tokens" ? <TokenDetails row={metricRow} /> : <div className="request-record-cost-detail">
        {active(metricRow) && !metricRow.cost_detail ? <p className="field-hint">请求仍在进行，费用正在核算。</p> : <CostDetails row={metricRow} pending={active(metricRow)} expanded />}
      </div>}
    </Dialog>}
  </>;
}

function MetricInfoButton({ row, kind, tooltipId, active: isActive, onShow, onHide, onClick }: {
  row: RequestLog;
  kind: "tokens" | "cost";
  tooltipId: string;
  active: boolean;
  onShow: (anchor: HTMLButtonElement) => void;
  onHide: (anchor: HTMLButtonElement) => void;
  onClick: () => void;
}) {
  const label = kind === "tokens" ? "Token" : "费用";
  return <button
    id={`request-${kind}-${row.id}`}
    className="request-record-info-button"
    type="button"
    aria-label={`查看${label}明细`}
    aria-describedby={isActive ? tooltipId : undefined}
    onPointerEnter={event => { if (event.pointerType !== "touch") onShow(event.currentTarget); }}
    onPointerLeave={event => { if (document.activeElement !== event.currentTarget) onHide(event.currentTarget); }}
    onFocus={event => onShow(event.currentTarget)}
    onBlur={event => onHide(event.currentTarget)}
    onClick={event => { onHide(event.currentTarget); onClick(); }}
  ><Info size={14} aria-hidden="true" /></button>;
}

function RequestMetricTooltip({ id, row, kind, anchor }: { id: string; row: RequestLog; kind: "tokens" | "cost"; anchor: HTMLButtonElement }) {
  const tooltip = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState({ left: 0, top: 0, side: "right" as "left" | "right" });
  useLayoutEffect(() => {
    function updatePosition() {
      if (!tooltip.current || !anchor.isConnected) return;
      const size = tooltip.current.getBoundingClientRect();
      const nextPosition = requestRecordTooltipPosition(anchor.getBoundingClientRect(), size, {
        width: document.documentElement.clientWidth || window.innerWidth,
        height: window.innerHeight,
      });
      setPosition(nextPosition);
    }
    updatePosition();
    window.addEventListener("resize", updatePosition);
    window.addEventListener("scroll", updatePosition, true);
    return () => {
      window.removeEventListener("resize", updatePosition);
      window.removeEventListener("scroll", updatePosition, true);
    };
  }, [anchor]);
  return createPortal(<div ref={tooltip} id={id} className="request-metric-tooltip" role="tooltip" data-kind={kind} data-side={position.side} style={{ left: position.left, top: position.top }}>
    <strong className="request-metric-tooltip-heading">{kind === "tokens" ? "Token 用量明细" : "费用明细"}</strong>
    {kind === "tokens" ? <TokenDetails row={row} compact /> : <CostTooltipDetails row={row} />}
  </div>, document.body);
}

function CostTooltipDetails({ row }: { row: RequestLog }) {
  const { detail, label, total, warning } = requestCostTooltip(row);
  return <div className="request-cost-tooltip-details">
    {detail && <>
      <div className="request-tooltip-row"><span>基础估算</span><b>{detail.base}</b></div>
      <div className="request-tooltip-row"><span>渠道倍率</span><b>{detail.multiplier}</b></div>
      <div className="request-tooltip-row"><span>计价来源</span><b>{detail.source}</b></div>
      {detail.tier && <div className="request-tooltip-row"><span>计价区间</span><b>{detail.tier}</b></div>}
      {detail.model && <div className="request-tooltip-row"><span>计价模型</span><b>{detail.model}</b></div>}
    </>}
    <div className="request-tooltip-row request-tooltip-total"><span>{label}</span><b>{total}</b></div>
    {warning && <p className="request-tooltip-warning">{warning}</p>}
  </div>;
}

function TokenDetails({ row, compact = false }: { row: RequestLog; compact?: boolean }) {
  const values = requestTokenTooltip(row);
  return <div className="request-record-token-detail">
    {!compact && <p className="request-record-detail-model">{row.model || "未指定模型"}</p>}
    <dl>
      <div className="request-token-detail-input"><dt><FileText size={15} aria-hidden="true" />输入</dt><dd>{values.input}</dd></div>
      <div className="request-token-detail-output"><dt><FileText size={15} aria-hidden="true" />输出</dt><dd>{values.output}</dd></div>
      {(!compact || values.cacheReadRecorded) && <div className="request-token-detail-read"><dt><Database size={15} aria-hidden="true" />缓存读取</dt><dd>{values.cacheRead}</dd></div>}
      {(!compact || values.cacheWriteRecorded) && <div className="request-token-detail-write"><dt><DatabaseZap size={15} aria-hidden="true" />缓存写入</dt><dd>{values.cacheWrite}</dd></div>}
      <div className="request-token-detail-total"><dt><FileText size={15} aria-hidden="true" />总 Token</dt><dd>{values.total}</dd></div>
    </dl>
    {!compact && <p className="request-record-detail-note">输入总量包含缓存读取和缓存写入。总 Token 按输入与输出相加，不重复累计缓存明细。</p>}
  </div>;
}

export function RequestPreview({rows,dialog:Dialog}:{rows:RequestLog[];dialog:DialogComponent}) {
  const [selected,setSelected]=useState<number|null>(null);
  return <RequestIPLocations><div className="table-scroll"><table className="request-preview"><thead><tr><th>开始时间</th><th>模型／渠道</th><th>状态</th><th>Token</th><th>总耗时</th><th className="amount-column">费用估算</th><th>详情</th></tr></thead><tbody>
    {rows.map(row=>{
      const usage = requestUsage(row);
      const costKnown=!active(row) && row.cost_status!=="unknown";
      return <tr key={row.id}>
        <td>{new Date(row.started_at||row.created_at).toLocaleTimeString("zh-CN",{hour12:false,timeZone:"Asia/Shanghai"})}</td>
        <td><strong className={row.model ? "model-identifier" : undefined} title={row.model}>{row.model||"未指定模型"}</strong><small className="table-sub" title={row.channel_name}>{row.channel_name||"未选择渠道"}</small></td>
        <td><RequestStatusBadge row={row} /></td>
        <td>{usage.total == null ? usage.missing : count(usage.total)}</td>
        <td>{(row.duration_ms/1000).toFixed(2)} 秒</td>
        <td className="amount-column">{costKnown ? <><span className="financial-number">${(row.cost_micros/1e6).toFixed(6)}</span>{row.cny_micros != null && <small className="table-sub">{requestYuan(row)}</small>}{row.cost_status === "partial" && "（部分）"}</> : active(row) ? "等待核算" : "未知"}</td>
        <td><button className="text-button" aria-label={`查看请求 ${row.request_id}`} onClick={()=>setSelected(row.id)}>查看</button></td>
      </tr>;
    })}
    {!rows.length && <tr><td colSpan={7}>暂无请求记录</td></tr>}
  </tbody></table></div>{selected!==null && <Detail key={selected} id={selected} dialog={Dialog} close={()=>setSelected(null)}/>}</RequestIPLocations>;
}

export default function RequestHistory({ channels, dialog, revision, initialQuery = "" }: { channels: ChannelRow[]; dialog: DialogComponent; revision: number; initialQuery?: string }) {
  const [source, setSource] = useState<"recent" | "history" | "blocked">("recent");
  const [page, setPage] = useState(1);
  const [refreshRevision, setRefreshRevision] = useState(0);
  const [range, setRange] = useState<RequestRecordDateRange>(() => requestRecordInitialRange(new Date()));
  const [fromOverview, setFromOverview] = useState(() => /^(?:req|test)_[\w-]{20}$/.test(initialQuery));
  const summaryOnly = source === "history";
  const pageSize = requestPageSize(summaryOnly);
  const [query, setQuery] = useState(initialQuery);
  const [blockedDraft, setBlockedDraft] = useState("");
  const [blockedQuery, setBlockedQuery] = useState("");
  const [filters, setFilters] = useState<RequestHistoryFilters>(emptyRequestHistoryFilters);
  const [filterOptions, setFilterOptions] = useState<RequestFilterOptions>(emptyRequestFilterOptions);
  const historySnapshot = useRef<HistorySnapshot | null>(null);
  const [state, setState] = useState("");
  const [data, setData] = useState<RequestListResult | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const polling = requestHistoryPolling(summaryOnly, page, query, state, filters);
  useEffect(() => {
    const timer = setTimeout(() => setBlockedQuery(blockedDraft.trim()), 250);
    return () => clearTimeout(timer);
  }, [blockedDraft]);
  useEffect(() => {
    historySnapshot.current = null;
    setFilterOptions(emptyRequestFilterOptions);
  }, [range, source]);
  useEffect(() => {
    if (source === "blocked") return;
    setData(null);
    setError("");
    const controller = new AbortController();
    const { signal } = controller;
    let pending = false;
    async function load() {
      if (pending) return;
      pending = true;
      setLoading(true);
      try {
        const dates = requestRecordRangeParams(range);
        const params = requestHistoryParams(summaryOnly, page, query, state, filters, dates, fromOverview);
        const value = await api<RequestListResult>(`/${summaryOnly ? "request-summaries" : "requests"}?${params}`, "GET", undefined, signal);
        if (signal.aborted) return;
        if (fromOverview && !summaryOnly && !value.total) {
          setSource("history");
          setData(null);
          return;
        }
        const lastPage = Math.max(1, Math.ceil(value.total / pageSize));
        if (page > lastPage) { setPage(lastPage); return; }
        setData(value);
        setError("");
        if (!summaryOnly) {
          setFilterOptions(value.options ?? emptyRequestFilterOptions);
        } else {
          const scope = new URLSearchParams({ source: "history", ...dates });
          const snapshot = nextHistorySnapshot(historySnapshot.current, `${scope}:${revision}:${refreshRevision}`, value, polling, Date.now());
          if (snapshot) {
            const options = await api<RequestFilterOptions>(`/request-filter-options?${scope}`, "GET", undefined, signal);
            if (signal.aborted) return;
            historySnapshot.current = snapshot;
            setFilterOptions(options);
          }
        }
      } catch (error) { if (!signal.aborted) setError((error as Error).message); }
      finally { pending = false; if (!signal.aborted) setLoading(false); }
    }
    void load();
    const timer = polling ? window.setInterval(() => { if (!document.hidden) void load(); }, 2000) : undefined;
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [query, state, filters, revision, refreshRevision, summaryOnly, page, pageSize, range, source, fromOverview, polling]);
  const requestIPs = data?.items.flatMap(row => row.client_ip ? [row.client_ip] : []) ?? [];
  const hasFilters = source === "blocked" ? !!blockedDraft : !!query || !!state || Object.values(filters).some(Boolean);
  const restartFiltering = () => {
    setFromOverview(false);
    setPage(1);
  };
  const updateFilter = (name: keyof RequestHistoryFilters, value: string) => {
    setFilters(current => ({ ...current, [name]: value }));
    restartFiltering();
  };
  return <div className="request-history">
    <RequestRecordSummary revision={revision + refreshRevision} range={range} onRangeChange={next => { setRange(next); restartFiltering(); setData(null); }} />
    <RequestIPLocations key={String(summaryOnly)}>
    <section className="panel request-details-panel" aria-label="请求明细">
      <div className="request-source-tabs" role="group" aria-label="请求记录来源">
        {([["recent", "近期与正文", FileText], ["history", "历史摘要", Archive], ["blocked", "网关拦截", ShieldAlert]] as const).map(([id, label, Icon]) =>
          <button type="button" key={id} aria-pressed={source === id} onClick={() => {
            if (source === id) return;
            setSource(id); restartFiltering(); setState(""); setData(null); setError("");
          }}><Icon size={16} aria-hidden="true" />{label}</button>)}
      </div>
      <div className="request-toolbar">
        <div className="request-filter-fields">
          <label className="request-filter-field request-search-field">
            <span>搜索</span>
            {source === "blocked" ? <SearchInput id="request-record-search" aria-label="搜索请求记录" placeholder="状态、IP、密钥、原因或拦截编号" value={blockedDraft} onValueChange={setBlockedDraft} /> : <RequestFilterSelect id="request-record-search" label="搜索请求记录" all="全部搜索项" values={filterOptions.search} selected={query} onChange={value => { setQuery(value); restartFiltering(); }} />}
          </label>
          {source !== "blocked" && <>
            <label className="request-filter-field"><span>调用密钥</span><RequestFilterSelect label="按调用密钥筛选" all="全部密钥" values={filterOptions.keys} selected={filters.key} onChange={value => updateFilter("key", value)} /></label>
            <label className="request-filter-field"><span>模型</span><RequestFilterSelect label="按模型筛选" all="全部模型" values={filterOptions.models} selected={filters.model} onChange={value => updateFilter("model", value)} /></label>
            <label className="request-filter-field"><span>渠道</span><RequestFilterSelect label="按渠道筛选" all="全部渠道" values={filterOptions.channels} selected={filters.channel} onChange={value => updateFilter("channel", value)} /></label>
            <label className="request-filter-field"><span>请求类型</span><select aria-label="按请求类型筛选" value={filters.request_type} onChange={event => updateFilter("request_type", event.target.value)}>
              <option value="">全部类型</option><option value="stream">流式</option><option value="sync">非流式</option>
            </select></label>
            <label className="request-filter-field"><span>接入协议</span><select aria-label="按接入协议筛选" value={filters.protocol} onChange={event => updateFilter("protocol", event.target.value)}>
              <option value="">全部协议</option>{Object.entries(protocolNames).map(([id, label]) => <option key={id} value={id}>{label}</option>)}<option value="unknown">未知协议</option>
            </select></label>
            <label className="request-filter-field request-state-field"><span>状态</span><select aria-label="筛选请求状态" value={state} onChange={event => { setState(event.target.value); restartFiltering(); }}>
              <option value="">全部状态</option>{!summaryOnly && <option value="running">进行中</option>}<option value="completed">已完成</option><option value="failed">失败</option><option value="cancelled">客户端断开</option>
            </select></label>
          </>}
        </div>
        <div className="request-toolbar-actions">
          <button className="secondary" type="button" onClick={() => setRefreshRevision(current => current + 1)}><RefreshCw size={14} aria-hidden="true" />刷新</button>
          <button className="secondary" type="button" disabled={!hasFilters} onClick={() => {
            if (source === "blocked") { setBlockedDraft(""); setBlockedQuery(""); return; }
            setQuery(""); setFilters(emptyRequestHistoryFilters); setState(""); restartFiltering();
          }}><RotateCcw size={14} aria-hidden="true" />重置</button>
          {source !== "blocked" && requestIPs.length > 0 && <RequestIPLookupToolbar ips={requestIPs} />}
        </div>
      </div>
      {source === "blocked" ? <GatewayRejections query={blockedQuery} revision={revision + refreshRevision} /> : <>
        {fromOverview && summaryOnly && <p className="field-hint" role="status">近期缓存中未找到此请求，已切换至历史摘要。</p>}
        {error && <p className="form-error" role="alert">{error}</p>}
        {summaryOnly && (data?.data_warning || filterOptions.data_warning) && <p className="field-hint" role="status">{data?.data_warning || filterOptions.data_warning}</p>}
        <RequestIPLookupError />
        <RequestList rows={data?.items ?? []} channels={channels} dialog={dialog} summaryOnly={summaryOnly} loading={!data && loading} />
        {(data?.total ?? 0) > 0 && <div className="request-pagination">
          <span>共 {count(data?.total)} 条{!summaryOnly && !!data?.active && ` · ${count(data.active)} 条进行中`} · {polling ? "自动刷新" : "已暂停自动刷新"}</span>
          <Pagination page={page} pageSize={pageSize} total={data?.total ?? 0} disabled={loading && !data} onPageChange={setPage} />
        </div>}
        <p className="request-retention">{summaryOnly ? "摘要跨重启保留，不含正文或上游错误原文。默认保留 7 天、最多 5000 条，可在系统设置调整。" : "已结束请求及正文最多缓存 50 条、32 MiB，进行中请求另计。重启后仍可查看历史摘要。"}</p>
      </>}
    </section>
    </RequestIPLocations>
  </div>;
}
