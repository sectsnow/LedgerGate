import { yuan } from "../../web/src/cny";
import { accountNotes, displayAmount, finances, type Overview } from "./summary";

export const collectionTime = (value: number | string | null | undefined) => {
  const time = typeof value === "number" ? value : value ? Date.parse(value) : NaN;
  return Number.isFinite(time) ? new Date(time).toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false, timeZone: "Asia/Shanghai" }) : "时间未知";
};
export function Money({ value, currency }: { value: number | null; currency: string }) {
  const exact = displayAmount(value, currency, true);
  return <strong title={exact} aria-label={exact}>{displayAmount(value, currency)}</strong>;
}
function AssetAmount({ value, currency, estimate, converted, total, preferCNY }: {
  value: number | null; currency: string; estimate?: number; converted?: number; total: number; preferCNY: boolean;
}) {
  const original = <Money value={value} currency={currency} />;
  if (estimate == null) return original;
  return <>{preferCNY ? <strong>≈ {yuan(estimate)}</strong> : original}
    <small>{preferCNY ? displayAmount(value, currency) : `≈ ${yuan(estimate)}`} · 已折算 {converted}/{total}</small></>;
}

export default function AccountAssets({ overview, now, preferCNY }: { overview: Overview | null; now: number; preferCNY: boolean }) {
  const groups = overview ? finances(overview) : [];
  const today = new Date(now + 8 * 3600_000).toISOString().slice(0, 10);
  if (!overview || !groups.length) return <p className="empty">{overview ? "暂无上游账户" : "等待账户数据"}</p>;
  return <>
    {overview.accounts.some(account => account.id == null) && <p className="detail-line">服务端未提供完整采集详情字段；账户暂以序号显示，消费采集时间保持未知。升级服务端后可查看完整详情。</p>}
    <div className="finance-head"><span>余额</span><span>今日实际消费</span></div>
    {groups.map(group => {
      const accounts = overview.accounts.filter(account => account.currency.trim().toUpperCase() === group.currency);
      const problems = accounts.filter(account => accountNotes(account, today, now).length > 0).length;
      const paused = accounts.filter(account => !account.enabled).length;
      return <div className="finance-row" key={group.currency}>
        <div data-tone={group.balance == null ? undefined : group.balance < 0 ? "danger" : "balance"}><AssetAmount value={group.balance} currency={group.currency} estimate={group.balanceCNY} converted={group.balanceConverted} total={group.accounts} preferCNY={preferCNY} /><small>余额已采集 {group.balanceCount}/{group.accounts}</small></div>
        <div data-tone={group.today == null ? undefined : "cost"}><AssetAmount value={group.today} currency={group.currency} estimate={group.todayCNY} converted={group.todayConverted} total={group.accounts} preferCNY={preferCNY} /><small>消费已采集 {group.todayCount}/{group.accounts}</small></div>
        {!!group.staleRates && <p>{group.staleRates} 个账户的充值比例已过期，有旧值时沿用。</p>}
        <p>上游检查：{group.checkedCount === group.accounts ? `最早 ${collectionTime(group.oldestCheck)}` : `${group.checkedCount}/${group.accounts} 个账户时间已知`}</p>
        <p>消费成功采集：{group.todayCount > 0 && group.todayCheckedCount === group.todayCount ? `最早 ${collectionTime(group.oldestTodayCheck)}` : "时间未知，等待成功采集"}（非实时）</p>
        <details className="collection-details"><summary>查看 {group.accounts} 个账户采集详情{problems > 0 ? ` · ${problems} 个需关注` : paused ? "" : " · 正常"}{paused > 0 && ` · ${paused} 个已暂停`}</summary>
          <ul>{accounts.map((account, index) => {
            const notes = accountNotes(account, today, now);
            return <li key={account.id ?? index}><div className="collection-heading"><b>{account.name || `账户 ${index + 1}`}</b><span className="account-status" data-state={!account.enabled ? "paused" : account.status === "error" ? "error" : notes.length ? "warning" : "ok"}>{!account.enabled ? "已暂停" : notes.length ? "需关注" : "正常"}</span></div>
              <p>余额 {displayAmount(account.balance, account.currency)}{account.balance_cny != null && ` ≈ ${yuan(account.balance_cny)}`} · 今日 {account.today_date === overview.date ? displayAmount(account.today_used, account.currency) : "—"}{account.today_date === overview.date && account.today_cny != null && ` ≈ ${yuan(account.today_cny)}`}</p>
              <p>{!account.enabled ? "监控已暂停，保留上次数据；暂停期间不更新" : notes.length ? notes.join("；") : "余额与今日消费均已采集"}</p>
              <p>上游检查 {collectionTime(account.checked_at)} · 消费采集 {account.today_date === overview.date ? collectionTime(account.today_collected_at) : "等待今日采集"}</p>
            </li>;
          })}</ul>
        </details>
      </div>;
    })}
  </>;
}
