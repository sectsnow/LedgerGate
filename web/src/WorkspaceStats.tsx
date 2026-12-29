import { yuan } from "./cny";
import type { AccountSummary } from "./api";
import type React from "react";
import type {DataTone} from "./themes";

export const compact=(value:number)=>value.toLocaleString("zh-CN",{notation:"compact",maximumFractionDigits:1});
export const money=(value:number|null)=>value==null ? "—" : value.toLocaleString("zh-CN",{minimumFractionDigits:2,maximumFractionDigits:4});

export function StatsLoading({ label, overview = false }: { label: string; overview?: boolean }) {
  return (
    <div className="stats-loading" role="status">
      <p>{label}</p>
      <div className={`stats-grid ${overview ? "dashboard-stats" : "finance-stats"}`} aria-hidden="true">
        {Array.from({ length: 3 }, (_, index) => <div className="stat-card" key={index} />)}
      </div>
    </div>
  );
}

export function Stat({
  label,
  value,
  note,
  estimate,
  icon,
  tone = "traffic",
}: {
  label: string;
  value: React.ReactNode;
  note: string;
  estimate?: string;
  icon: React.ReactNode;
  tone?: DataTone;
}) {
  return (
    <div className="stat-card" data-tone={tone}>
      <div className="stat-label">
        {label}
        {icon}
      </div>
      <div className="stat-value">{value}</div>
      {estimate && <div className="stat-note financial-number">{estimate}</div>}
      <div className="stat-note">{note}</div>
    </div>
  );
}
export function financialAmount(value: number | null, currency: string): string {
  if (value === null) return "—";
  const amount = value.toLocaleString("zh-CN", {
    minimumFractionDigits: 2,
    maximumFractionDigits: 4,
  });
  return currency === "USD"
    ? `$${amount}`
    : `${amount} ${currency || "未设置单位"}`;
}

export function accountEstimate(summary: AccountSummary | undefined, field: "balance" | "today" | "used") {
  const value = summary?.[`${field}_cny`];
  if (!summary || value == null) return "";
  const count = summary[`cny_${field}_accounts`];
  return `约 ${yuan(value)} · 已折算 ${count}/${summary.accounts}${summary.cny_stale_accounts ? ` · ${summary.cny_stale_accounts} 个比例过期` : ""}`;
}
