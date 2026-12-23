import type { AccountRow, Channel } from "./api";

export const strategyNames: Record<string, string> = {
  manual: "手动选择",
  weighted: "加权轮询",
  priority: "优先级故障转移",
};

export function protocolsOf(channel?: Channel): string[] {
  if (channel?.protocols?.length) return channel.protocols;
  return channel?.protocol ? [channel.protocol] : [];
}

export function formatChannelLabel(channelName: string, accountName?: string): string {
  if (!accountName || channelName === accountName || channelName.startsWith(`${accountName} · `)) {
    return channelName;
  }
  return `${accountName} / ${channelName}`;
}

export function channelLabel(channel: Channel, accounts: AccountRow[]): string {
  const accountName = accounts.find(
    (row) => row.account.id === channel.account_id,
  )?.account.name;
  return accountName ? formatChannelLabel(channel.name, accountName) : `直连供应商 / ${channel.name}`;
}

export const date = (value: string | null) =>
  value
    ? new Date(value).toLocaleString("zh-CN", { hour12: false })
    : "尚未采集";
export function relativeTime(value: string) {
  const elapsed = Date.now() - new Date(value).getTime();
  if (!Number.isFinite(elapsed)) return "时间未知";
  if (elapsed < 60_000) return "刚刚";
  if (elapsed < 3_600_000) return `${Math.floor(elapsed / 60_000)}分钟前`;
  if (elapsed < 86_400_000) return `${Math.floor(elapsed / 3_600_000)}小时前`;
  return `${Math.floor(elapsed / 86_400_000)}天前`;
}

export const multiplier = (value: number | null) =>
  value == null
    ? "上游未提供"
    : `${value.toLocaleString("zh-CN", { maximumFractionDigits: 10 })}×`;
