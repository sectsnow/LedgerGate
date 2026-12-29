export type CNYTotals = { cny_micros?: number; cny_known?: number; cny_partial?: number };

export function yuan(value: number | null | undefined) {
  return value == null ? "—" : "¥" + value.toLocaleString("zh-CN", { minimumFractionDigits: 2, maximumFractionDigits: 6 });
}

export function requestYuan(row: { cny_micros?: number; cny_partial?: boolean }) {
  return row.cny_micros == null ? "" : ` ≈ ${yuan(row.cny_micros / 1e6)}${row.cny_partial ? "（部分）" : ""}`;
}

export function cnySubtotal(row: CNYTotals, count: number) {
  if (!row.cny_known || row.cny_micros == null) return "";
  return `约 ${yuan(row.cny_micros / 1e6)} · ${cnyCoverage(row, count)}`;
}

export function cnyCoverage(row: CNYTotals, count: number) {
  return `已折算 ${row.cny_known ?? 0}/${count}${row.cny_partial ? `（含 ${row.cny_partial} 次部分）` : ""}`;
}

export function addCNY(sum: CNYTotals, row: CNYTotals) {
  return {
    cny_micros: (sum.cny_micros ?? 0) + (row.cny_micros ?? 0),
    cny_known: (sum.cny_known ?? 0) + (row.cny_known ?? 0),
    cny_partial: (sum.cny_partial ?? 0) + (row.cny_partial ?? 0),
  };
}
