import { requestYuan } from "./cny.ts";
import type { ReactNode } from "react";
import { ArrowRight, BrainCircuit, ChevronRight, CircleAlert, Clock3, Coins, FileInput, FileOutput, FileText, Gauge, HardDriveDownload, HardDriveUpload, KeyRound, Network, Percent, Radio, ReceiptText, Timer } from "lucide-react";
import type { ChannelRow, RequestLog } from "./api";
import type { DataTone } from "./themes";
import { averageOutputTPS, requestTiming } from "./requestTiming";
import { requestEndLabel } from "./requestEnd";
import RequestIPLocation from "./RequestIPLocation";
import { Badge, ProtocolBadge } from "./WorkspaceControls";
import { formatChannelLabel } from "./workspaceFormat";
import { requestUsage } from "./requestRecordTooltip";
import "./request-metrics.css";

const exact = (value: number) => value.toLocaleString("en-US", { maximumFractionDigits: 0 });
const money = (micros: number) => `$${(micros / 1e6).toFixed(6)}`;
const duration = (ms: number) => `${(ms / 1000).toFixed(2)}s`;
const date = (value: string) => new Date(value).toLocaleString("zh-CN", { hour12: false });

function Metric({ icon, label, value, title, tone = "traffic" }: { icon?: ReactNode; label: string; value: ReactNode; title?: string; tone?: DataTone }) {
  return (
    <span className="request-metric" title={title} data-tone={tone}>
      {icon && <span className="request-metric-icon" aria-hidden="true">{icon}</span>}
      <span><small>{label}</small><strong>{value}</strong></span>
    </span>
  );
}

export function RequestStatusBadge({ row, showCode = false }: { row: RequestLog; showCode?: boolean }) {
  let status = "pending";
  let label = "进行中";
  if (row.state === "interrupted") {
    status = "failed";
    label = "已中断";
  } else if (row.state === "streaming") {
    label = requestTiming(row).firstContentMS == null ? "已接收响应" : "输出中";
  } else if (row.status === 0 && row.retry_at) {
    label = "等待重试";
  } else if (row.state !== "running" && row.status > 0) {
    status = row.status === 429 ? "limited" : row.status >= 400 ? "failed" : "ok";
    label = row.status === 499 ? "客户端断开" : row.status >= 400 ? "失败" : "成功";
  }
  const title = row.status === 499 ? "客户端请求已取消或下游连接写入失败，不一定是用户主动取消；上游仍可能计费。" : undefined;
  return <Badge status={status} title={title}>{label}{showCode && row.status > 0 && <code className="http-status-code">{row.status}</code>}</Badge>;
}

export function CostDetails({ row, pending, expanded = false }: { row: RequestLog; pending: boolean; expanded?: boolean }) {
  const detail = row.cost_detail;
  const usage = requestUsage(row);
  const usageKnown = usage.total != null;
  const unavailable = pending ? "等待核算" : "无法估算";
  const missingUsage = pending ? "等待用量" : "用量缺失";
  const partial = row.cost_status === "partial";
  const total = pending || row.cost_status === "unknown" ? unavailable : money(row.cost_micros) + requestYuan(row);
  const finalCost = pending ? null : detail?.attempt_cost_micros ?? (row.attempts <= 1 || row.metrics_version < 3 ? row.cost_status === "unknown" ? null : row.cost_micros : null);
  if (row.summary_only || !detail) {
    if (pending) return null;
    return <div className="request-log-footer"><span>{partial ? "已知费用小计" : "费用估算"} <span className="financial-number">{total}</span>{partial ? "，部分尝试费用未知。" : "，以上游账单为准。"}</span>{row.finished_at && <time dateTime={row.finished_at}>结束于 {date(row.finished_at)}</time>}</div>;
  }
  const read = row.cache_read_tokens;
  const write = row.cache_write_tokens;
  const write1h = Math.min(Math.max(row.cache_write_1h_tokens, 0), write);
  const lines = [
    { label: "普通输入", recorded: usage.input != null, tokens: Math.max(row.input_tokens - read - write, 0), rate: detail.rates.input },
    { label: "缓存读取", recorded: usage.cacheRead != null, tokens: read, rate: detail.rates.cache_read, fallback: true },
    { label: "缓存写入（5分钟）", recorded: usage.cacheWrite != null, tokens: write - write1h, rate: detail.rates.cache_write, fallback: true },
    { label: "缓存写入（1小时）", recorded: usage.cacheWrite != null, tokens: write1h, rate: detail.rates.cache_write_1h, fallback: true },
    { label: "输出", recorded: usage.output != null, tokens: row.output_tokens, rate: detail.rates.output },
  ];
  return (
    <details className="request-fee-details" open={expanded}>
      <summary><span className="request-fee-label"><ChevronRight size={13} className="request-fee-chevron" aria-hidden="true" /><ReceiptText size={14} aria-hidden="true" />费用明细{detail.tier && <span>{detail.tier}</span>}</span>{row.finished_at && <time dateTime={row.finished_at}>结束于 {date(row.finished_at)}</time>}</summary>
      <div className="request-fee-content">
        <p className="request-log-note">{detail.source === "manual" ? "手动价格" : detail.source || "价格来源未记录"}{detail.reference ? " · 公开参考价" : ""}{detail.price_model && ` · ${detail.price_model}`}{detail.source_url && <> · <a href={detail.source_url} target="_blank" rel="noreferrer">查看来源</a></>}</p>
        {detail.mode === "token" ? (
          <div className="table-scroll"><table className="request-fee-table"><thead><tr><th>项目</th><th>Token 数</th><th className="amount-column">美元 / 百万 Token</th><th className="amount-column">基础估算</th></tr></thead><tbody>
            {lines.map(line => {
              const fallback = line.rate == null && line.fallback && line.tokens > 0;
              const rate = fallback ? detail.rates.input : line.rate;
              return <tr key={line.label}>
                <td>{line.label}{fallback && <small>按普通输入价估算</small>}</td>
                <td>{line.recorded ? exact(line.tokens) : missingUsage}</td>
                <td className="financial-number amount-column">{rate == null ? "未提供" : `$${(rate / 1e6).toLocaleString("en-US", { maximumFractionDigits: 6 })}`}</td>
                <td className="financial-number amount-column">{!usageKnown || pending ? unavailable : !line.recorded ? "—" : line.tokens === 0 ? "$0.000000" : rate == null ? unavailable : `$${(line.tokens * rate / 1e12).toFixed(9)}`}</td>
              </tr>;
            })}
          </tbody></table></div>
        ) : <p>{detail.mode === "request" ? <>按次计价 · {detail.unit_price == null ? "单价未提供" : <><span className="financial-number">{money(detail.unit_price)}</span> / 次</>}</> : "当前用量不足以核算图片或视频费用。"}</p>}
        <div className="request-fee-total">
          <span>{detail.rates_include_multiplier ? "单价合计（已含倍率）" : "基础估算"} <strong className="financial-number">{finalCost == null ? unavailable : money(detail.base_cost_micros)}</strong></span>
          <span>渠道倍率 <strong>{detail.multiplier == null ? "未提供" : `${detail.multiplier}×`}</strong>{detail.rate_group && ` · ${detail.rate_group}`}</span>
          <span>{detail.rates_include_multiplier ? "单价已含倍率，不再重复相乘" : detail.multiplier_applied ? "已应用倍率" : detail.source === "manual" ? "手动单价，不额外乘倍率" : detail.multiplier_stale ? "倍率过期，暂用基础估算" : "未应用倍率"}</span>
          {row.attempts > 1 && row.metrics_version >= 3 && <span>最终尝试估算 <strong className="financial-number">{finalCost == null ? unavailable : money(finalCost)}</strong></span>}
          <span>{partial ? "已知费用小计" : "本次费用估算"} <strong className="financial-number">{total}</strong></span>
        </div>
        {!pending && row.cost_status === "unknown" && <p className="request-log-note">{!usageKnown ? "用量缺失或无效，无法估算费用。" : "当前计价信息不足，无法估算费用。"}已结束请求不会自动补算，以上游账单为准。</p>}
        {partial && <p className="request-log-note">部分上游尝试的费用未知。已知金额计入网关预算。</p>}
        <p className="request-log-note">每次尝试的费用估算四舍五入至 6 位美元小数。{detail.note}</p>
      </div>
    </details>
  );
}

export default function RequestMetrics({ row, channel, small = false, detail = false, children }: { row: RequestLog; channel?: ChannelRow; small?: boolean; detail?: boolean; children?: ReactNode }) {
  const pending = row.state === "running" || row.state === "streaming";
  const modern = row.metrics_version > 0;
  const usage = requestUsage(row);
  const missing = modern ? usage.missing : "未记录";
  const input = usage.input == null ? missing : exact(usage.input);
  const output = usage.output == null ? missing : exact(usage.output);
  const timing = requestTiming(row);
  const timingValue = (ms: number | null | undefined, waiting: string) => ms == null ? pending ? waiting : "未记录" : duration(ms);
  const first = timing.firstWordMS == null && !row.stream ? "不适用" : timingValue(timing.firstWordMS, "等待输出");
  const tps = modern ? averageOutputTPS(usage.output, row.duration_ms) : null;
  const hit = usage.hit;
  const channelName = row.channel_name || channel?.channel.name || (row.channel_id ? `渠道 #${row.channel_id}` : "未选择渠道");
  const channelLabel = formatChannelLabel(channelName, row.account_name);
  const showRouting = row.routing_reason && (detail || !["按优先级选择可用成员", "按权重分配到此成员", "使用手动选定的成员", "备用亲和期内继续使用当前成员"].includes(row.routing_reason));
  const cost = pending ? "等待核算" : row.cost_status === "unknown" ? "无法估算" : <><span className="financial-number">{money(row.cost_micros)}{requestYuan(row)}</span>{row.cost_status === "partial" && "（部分）"}</>;
  const startedAt = row.started_at || row.created_at;
  const started = date(startedAt);
  const timeLabel = modern ? "开始时间" : "记录时间";
  const keyName = row.key_name || (row.key_id ? `密钥 #${row.key_id} · 名称未记录` : "未记录密钥");
  const requestMode = `${row.stream ? "流式 SSE" : "非流式"} · 尝试 ${row.attempts} 次`;
  const metadata = <>
    <Metric icon={<Clock3 size={16} />} label={timeLabel} value={<time dateTime={startedAt}>{started}</time>} title={`${timeLabel} ${started}`} />
    <Metric icon={<KeyRound size={16} />} label="调用密钥" title={`调用密钥 ${keyName}`} value={<span className="request-context-key">{keyName}</span>} />
    <RequestIPLocation ip={row.client_ip} />
  </>;
  return (
    <article className={`request-log-card${small ? " request-log-compact" : ""}`} aria-label={`${row.model || "无模型"} 请求 ${row.request_id}`}>
      <div className="request-log-heading">
        <div className="request-log-chain">
          <span className="request-log-symbol" aria-hidden="true"><Network size={16} /></span>
          <strong className={row.model ? "model-identifier" : undefined} title={row.model || undefined}>{row.model || "无模型"}</strong>
          <ProtocolBadge protocol={row.protocol}>
            {!detail && <span className="request-protocol-mode" title={requestMode}>
              {row.stream ? "SSE" : "非流式"}{row.attempts !== 1 && ` · ${row.attempts} 次`}
            </span>}
          </ProtocolBadge>
          {row.reasoning_effort && <span className="badge" data-tone="usage" title="请求的推理强度"><BrainCircuit size={14} aria-hidden="true" />{row.reasoning_effort}</span>}
          <ArrowRight size={16} className="request-chain-arrow" />
          {row.upstream_protocol !== row.protocol && <ProtocolBadge protocol={row.upstream_protocol} fallback="未记录协议" />}
          <span className="badge request-channel" title={channelLabel}><span>{channelLabel}</span></span>
          {(detail || row.upstream_model !== row.model) && <code title={row.upstream_model}>{row.upstream_model || "未记录上游模型"}</code>}
          {!detail && metadata}
        </div>
        <RequestStatusBadge row={row} showCode />
        {children}
      </div>
      <div className="request-log-metrics">
        <Metric icon={<Timer size={16} />} label="总耗时" value={duration(row.duration_ms)} />
        <Metric icon={<Radio size={16} />} label="首字" value={first} title="从收到请求到收到上游首个语义事件；Responses 思考项目开始也计入，初始化和心跳不计入。包含此前重试等待，旧口径记录不补造。" />
        {!small && <>
          <Metric tone="usage" icon={<FileInput size={16} />} label="输入总量" value={input} title="包含普通输入、缓存读取和缓存写入。" />
          <Metric tone="usage" icon={<FileText size={16} />} label="未缓存输入" value={usage.input != null && usage.cacheRead != null && usage.input >= usage.cacheRead ? exact(usage.input - usage.cacheRead) : missing} title="输入总量减去缓存读取，包含可能发生的缓存写入；无需上游提供缓存写入数量即可计算。" />
          <Metric tone="usage" icon={<HardDriveDownload size={16} />} label="缓存读取" value={usage.cacheRead != null ? exact(usage.cacheRead) : missing} />
          <Metric tone="usage" icon={<Percent size={16} />} label="缓存命中率" value={hit == null ? missing : `${hit.toFixed(2)}%`} title="缓存读取 Token ÷ 输入总 Token。" />
          <Metric tone="usage" icon={<HardDriveUpload size={16} />} label="缓存写入" value={usage.cacheWrite != null ? exact(usage.cacheWrite) : missing} title="仅显示上游明确返回的缓存写入数量；未提供不代表 0，也不影响未缓存输入的计算。" />
          <Metric tone="usage" icon={<FileOutput size={16} />} label="输出总量" value={output} title={row.reasoning_tokens == null ? "上游返回的输出 Token 总量。" : `包含 ${exact(row.reasoning_tokens)} 个推理 Token，不重复计费。`} />
        </>}
        <Metric icon={<Gauge size={16} />} label="平均 TPS" value={tps == null ? pending && usage.output == null && !row.usage_warning ? "等待用量" : "无法计算" : `${tps.toLocaleString("en-US", { maximumFractionDigits: 2 })} t/s`} title="输出 Token 总数 ÷ 完整请求耗时，包含排队、思考、网络及重试等待；缺少有效用量或耗时时无法计算。适用于流式和非流式，不代表模型纯生成速度。" />
        <Metric tone="cost" icon={<Coins size={16} />} label={modern ? "费用估算" : "历史估算"} value={cost} title={row.cost_warning || undefined} />
      </div>
      {detail && <div className="request-log-context">
        {metadata}
        <Metric icon={<Radio size={16} />} label="请求方式" value={requestMode} />
      </div>}
      {detail && <dl className="request-detail-timings">
        <div><dt>首字节耗时</dt><dd>{timingValue(row.first_byte_ms, "等待响应")}</dd></div>
        <div title="从收到请求到收到首段正文、公开思考文本或工具内容；加密思考不等同于可见内容。"><dt>首内容</dt><dd>{timing.firstContentMS == null && !row.stream ? "不适用" : timingValue(timing.firstContentMS, "等待输出")}</dd></div>
        <div title="从首内容到上游流结束；整包返回时无法据此推算模型生成速度。"><dt>输出阶段耗时</dt><dd>{row.generation_ms == null && !row.stream ? "不适用" : timingValue(row.generation_ms, "等待结束")}</dd></div>
      </dl>}
      {(row.error || row.cost_warning || row.usage_warning) && <p className="request-log-warning" role="status"><CircleAlert size={15} />{[row.error, row.cost_warning, row.usage_warning].filter((item, index, values) => item && values.indexOf(item) === index).join("；")}</p>}
      {showRouting && <p className="request-log-note">选路说明：{row.routing_reason}{row.retry_at && ` · 预计重试于 ${date(row.retry_at)}`}</p>}
      {row.finish_reason && (detail || row.finish_reason !== "stop") && <p className="request-log-note">上游结束原因：{requestEndLabel(row.finish_reason, row.incomplete_reason)}</p>}
      {!small && <CostDetails row={row} pending={pending} />}
    </article>
  );
}
