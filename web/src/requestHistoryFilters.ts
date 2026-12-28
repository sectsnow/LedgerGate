import type { RequestListResult } from "./api";

export const emptyRequestHistoryFilters = { key: "", model: "", channel: "", protocol: "", request_type: "" };
export type RequestHistoryFilters = typeof emptyRequestHistoryFilters;

export const requestPageSize = (history: boolean) => history ? 50 : 20;

export function requestHistoryPolling(history: boolean, page: number, query: string, state: string, filters: RequestHistoryFilters) {
  return !history || (page === 1 && !query && !state && !Object.values(filters).some(Boolean));
}

export function requestHistoryParams(history: boolean, page: number, query: string, state: string, filters: RequestHistoryFilters, range: Record<string, string>, fromOverview = false) {
  const params = new URLSearchParams({ q: query, state, ...filters, ...range, page: String(page), page_size: String(requestPageSize(history)) });
  if (!fromOverview) params.set("match", "exact");
  if (!history) params.set("include_options", "1");
  return params;
}

export type HistorySnapshot = { scope: string; rows: string; refreshedAt: number };

// 只有未筛选的首页能反映摘要变化。持续有新请求时合并刷新，避免每两秒重扫历史。
export function nextHistorySnapshot(previous: HistorySnapshot | null, scope: string, page: RequestListResult, polling: boolean, now: number): HistorySnapshot | null {
  const rows = polling ? [page.total, page.oldest_id, ...page.items.map(row => row.id)].join(",") : "";
  if (!previous || previous.scope !== scope) return { scope, rows, refreshedAt: 0 };
  if (!polling || previous.rows === rows || (previous.refreshedAt && now - previous.refreshedAt < 10_000)) return null;
  return { scope, rows, refreshedAt: now };
}

export const requestOptionHeight = 32;

export function requestOptions(values: string[], selected: string, query: string) {
  const options = selected && !values.includes(selected) ? ["", selected, ...values] : ["", ...values];
  if (!query) return options;
  const search = query.toLowerCase();
  return options.filter(value => value.toLowerCase().includes(search));
}

export function requestOptionWindow(length: number, scrollTop: number) {
  const first = Math.min(Math.floor(scrollTop / requestOptionHeight), Math.max(0, length - 8));
  return { start: Math.max(0, first - 3), end: Math.min(length, first + 12) };
}
