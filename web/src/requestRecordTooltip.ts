import type { RequestLog } from "./api";

const count = (value: number) => value.toLocaleString("zh-CN");
const active = (row: RequestLog) => row.state === "running" || row.state === "streaming";

export function requestTokenTooltip(row: RequestLog) {
  const pending = active(row);
  const known = !row.metrics_version || row.usage_recorded && !row.usage_warning;
  const value = (tokens: number, recorded = true) => {
    if (!known) return pending && !row.usage_warning ? "等待用量" : "未提供";
    return recorded ? count(tokens) : "未提供";
  };
  const cacheReadRecorded = row.cache_read_recorded || row.cache_read_tokens > 0;
  const cacheWriteRecorded = row.cache_write_recorded || row.cache_write_tokens > 0;
  return {
    input: value(row.input_tokens), output: value(row.output_tokens),
    cacheRead: value(row.cache_read_tokens, cacheReadRecorded),
    cacheWrite: value(row.cache_write_tokens, cacheWriteRecorded),
    cacheReadRecorded, cacheWriteRecorded,
    total: value(row.input_tokens + row.output_tokens),
  };
}

export function requestCostTooltip(row: RequestLog) {
  const pending = active(row);
  const cost = pending ? "等待核算" : row.cost_status === "unknown" ? "未知" : `$${(row.cost_micros / 1e6).toFixed(6)}`;
  const detail = row.cost_detail;
  return {
    label: row.cost_status === "partial" ? "已知费用小计" : "费用估算",
    total: cost,
    detail: detail && {
      base: `$${(detail.base_cost_micros / 1e6).toFixed(6)}`,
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
