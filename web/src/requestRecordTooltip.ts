import { requestYuan } from "./cny.ts";
import type { RequestLog } from "./api";

const count = (value: number) => value.toLocaleString("zh-CN");
const active = (row: RequestLog) => row.state === "running" || row.state === "streaming";

export function requestUsage(row: RequestLog) {
  // 旧摘要没有分项标记，只有完整用量才能按旧口径回显。
  const legacy = row.input_recorded == null && row.output_recorded == null &&
    (!row.metrics_version || row.usage_recorded && !row.usage_warning);
  const input = row.input_recorded || legacy ? row.input_tokens : null;
  const output = row.output_recorded || legacy ? row.output_tokens : null;
  const cacheRead = row.cache_read_recorded || row.cache_read_tokens > 0 ? row.cache_read_tokens : null;
  const cacheWrite = row.cache_write_recorded || row.cache_write_tokens > 0 ? row.cache_write_tokens : null;
  const total = input != null && output != null && !row.usage_warning ? input + output : null;
  const hit = input != null && input > 0 && cacheRead != null && cacheRead >= 0 && cacheRead <= input
    ? cacheRead / input * 100 : null;
  const missing = active(row) && !row.usage_warning ? "等待用量" : "未提供";
  return { input, output, cacheRead, cacheWrite, total, hit, missing };
}

export function requestTokenTooltip(row: RequestLog) {
  const usage = requestUsage(row);
  const value = (tokens: number | null) => tokens == null ? usage.missing : count(tokens);
  return {
    input: value(usage.input), output: value(usage.output),
    cacheRead: value(usage.cacheRead), cacheWrite: value(usage.cacheWrite),
    cacheReadRecorded: usage.cacheRead != null, cacheWriteRecorded: usage.cacheWrite != null,
    total: value(usage.total),
  };
}

export function requestCostTooltip(row: RequestLog) {
  const pending = active(row);
  const cost = pending ? "等待核算" : row.cost_status === "unknown" ? "未知" : `$${(row.cost_micros / 1e6).toFixed(6)}`;
  const detail = row.cost_detail;
  return {
    label: row.cost_status === "partial" ? "已知费用小计" : "费用估算",
    total: pending || row.cost_status === "unknown" ? cost : cost + requestYuan(row),
    detail: detail && {
      base: pending || row.cost_status === "unknown" ? cost : `$${(detail.base_cost_micros / 1e6).toFixed(6)}`,
      multiplier: detail.multiplier == null ? "未提供" : `${detail.multiplier}×`,
      source: detail.source === "manual" ? "手动价格" : detail.source || "未记录",
      tier: detail.tier,
      model: detail.price_model,
    },
    warning: row.cost_warning,
  };
}

export function requestRecordTooltipPosition(
  anchor: Pick<DOMRect, "left" | "right" | "top" | "height">,
  tooltip: Pick<DOMRect, "width" | "height">,
  viewport: { width: number; height: number },
): { left: number; top: number; side: "left" | "right" } {
  const margin = 8;
  const gap = 8;
  const rightSpace = viewport.width - anchor.right - gap - margin;
  const leftSpace = anchor.left - gap - margin;
  const side = rightSpace >= tooltip.width || rightSpace >= leftSpace ? "right" : "left";
  const requestedLeft = side === "right" ? anchor.right + gap : anchor.left - tooltip.width - gap;
  const maxLeft = Math.max(margin, viewport.width - tooltip.width - margin);
  const maxTop = Math.max(margin, viewport.height - tooltip.height - margin);
  return {
    left: Math.min(Math.max(requestedLeft, margin), maxLeft),
    top: Math.min(Math.max(anchor.top + anchor.height / 2 - tooltip.height / 2, margin), maxTop),
    side,
  };
}
