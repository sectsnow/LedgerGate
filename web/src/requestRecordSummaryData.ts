import type { RequestRecordStats } from "./api";
import type { RequestRecordDistribution } from "./api";
import type { RequestTrendPoint } from "./requestTrendData";

const dayMS = 86_400_000;
const beijingDate = new Intl.DateTimeFormat("en-CA", { timeZone: "Asia/Shanghai" });
const dayLabel = new Intl.DateTimeFormat("zh-CN", { timeZone: "Asia/Shanghai", month: "2-digit", day: "2-digit" });
const fullDate = new Intl.DateTimeFormat("zh-CN", { timeZone: "Asia/Shanghai", year: "numeric", month: "2-digit", day: "2-digit" });
const hourLabel = new Intl.DateTimeFormat("zh-CN", { timeZone: "Asia/Shanghai", hourCycle: "h23", hour: "2-digit" });
const fullTime = new Intl.DateTimeFormat("zh-CN", { timeZone: "Asia/Shanghai", hourCycle: "h23", hour: "2-digit", minute: "2-digit" });

export type RequestRecordDateRange = { start: string; end: string; rolling24h?: true };

export function requestRecordDistributionRows(items: RequestRecordDistribution[], metric: "tokens" | "cost" | "cny") {
  const value = (item: RequestRecordDistribution) => metric === "tokens" ? item.tokens : metric === "cny" ? item.cny_micros ?? 0 : item.cost_micros;
  return items.filter(item => metric !== "cny" || item.cny_known).sort((left, right) => value(right) - value(left)).slice(0, 5);
}

export function requestRecordInitialRange(_now: Date): RequestRecordDateRange {
	return { start: "", end: "", rolling24h: true };
}

export function requestRecordRangeParams(range: RequestRecordDateRange): Record<string, string> {
	return range.rolling24h ? { range: "24h" } : { start: range.start, end: range.end };
}

export function requestRecordGranularity(range: RequestRecordDateRange): "hour" | "day" {
  return range.rolling24h || Date.parse(range.end) - Date.parse(range.start) < 7 * dayMS ? "hour" : "day";
}

export function requestRecordDatePresets(now: Date) {
  const today = beijingDate.format(now);
  const [year, month] = today.split("-").map(Number);
  const dateAt = (day: number) => beijingDate.format(new Date(now.getTime() + day * dayMS));
  const monthStart = `${year}-${String(month).padStart(2, "0")}-01`;
  const previousMonthStart = beijingDate.format(new Date(Date.UTC(year, month - 2, 1)));
  const previousMonthEnd = beijingDate.format(new Date(Date.UTC(year, month - 1, 0)));
  return [
    { label: "今天", range: { start: today, end: today } },
    { label: "昨天", range: { start: dateAt(-1), end: dateAt(-1) } },
		{ label: "近24小时", range: { start: "", end: "", rolling24h: true } },
    { label: "近7天", range: { start: dateAt(-6), end: today } },
    { label: "近14天", range: { start: dateAt(-13), end: today } },
    { label: "近30天", range: { start: dateAt(-29), end: today } },
    { label: "本月", range: { start: monthStart, end: today } },
    { label: "上月", range: { start: previousMonthStart, end: previousMonthEnd } },
  ];
}

export function requestRecordTrendPoints(stats: RequestRecordStats): RequestTrendPoint[] {
  const populated = new Map(stats.series.map(point => [point.at, point]));
  return Array.from({ length: stats.buckets }, (_, index) => {
    const at = stats.start + index * stats.step;
    const point = populated.get(at);
    const timestamp = new Date(at * 1000);
    return {
      label: stats.step < 86400 ? hourLabel.format(timestamp) : dayLabel.format(timestamp),
      title: `${fullDate.format(timestamp)} ${fullTime.format(timestamp)}`,
      requests: point?.requests ?? 0,
      errors: point?.errors ?? 0,
      input_tokens: point?.input_tokens ?? 0,
      output_tokens: point?.output_tokens ?? 0,
      cny_micros: point?.cny_micros ?? 0,
      cny_known: point?.cny_known ?? 0,
      cny_partial: point?.cny_partial ?? 0,
      cost_micros: point?.cost_micros ?? 0,
      cost_unknown_requests: point?.cost_unknown_requests ?? 0,
      cost_partial_requests: point?.cost_partial_requests ?? 0,
    };
  });
}
