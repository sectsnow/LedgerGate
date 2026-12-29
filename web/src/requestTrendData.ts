import type { CNYTotals } from "./cny";

export type RequestTrendPoint = CNYTotals & {
  label: string;
  title: string;
  requests: number;
  errors?: number;
  input_tokens?: number;
  output_tokens?: number;
  cost_micros?: number;
  cost_unknown_requests?: number;
  cost_partial_requests?: number;
};
export type RequestTrendMetric = "requests" | "tokens" | "cost" | "cny";
type TrendKey = "requests" | "errors" | "input_tokens" | "output_tokens" | "cost_micros" | "cny_micros";
export const requestTrendMetrics: Record<RequestTrendMetric, { label: string; series: { key: TrendKey; label: string; color: string; marker: "circle" | "square" }[] }> = {
  requests: { label: "请求量", series: [
    { key: "requests", label: "总请求", color: "var(--data-traffic)", marker: "circle" },
    { key: "errors", label: "失败／取消", color: "var(--danger)", marker: "square" },
  ] },
  tokens: { label: "Token 用量", series: [
    { key: "input_tokens", label: "输入 Token", color: "var(--data-usage)", marker: "circle" },
    { key: "output_tokens", label: "输出 Token", color: "var(--usage-secondary)", marker: "square" },
  ] },
  cny: { label: "人民币", series: [
    { key: "cny_micros", label: "人民币估算", color: "var(--data-cost)", marker: "circle" },
  ] },
  cost: { label: "美元", series: [
    { key: "cost_micros", label: "估算费用", color: "var(--data-cost)", marker: "circle" },
  ] },
};

export function requestTrendValue(point: RequestTrendPoint, key: TrendKey): number | null {
  // 全部请求费用未知时留空，避免把未计费的小计画成确定的零费用。
  if (key === "cost_micros" && (point.cost_unknown_requests === undefined || (point.requests > 0 && point.cost_unknown_requests >= point.requests))) return null;
  if (key === "cny_micros" && !point.cny_known) return point.requests ? null : 0;
  return point[key] ?? null;
}

export function requestTrendFormat(metric: RequestTrendMetric, value: number): string {
  return metric === "cost" || metric === "cny" ? `${metric === "cny" ? "¥" : "$"}${(value / 1e6).toLocaleString("zh-CN", { minimumFractionDigits: 2, maximumFractionDigits: 6 })}` : value.toLocaleString("zh-CN");
}
