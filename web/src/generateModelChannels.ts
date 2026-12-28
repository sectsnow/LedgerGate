import type { AccountRow, ChannelRow } from "./api";

export type GenerateModelChannelGroup = {
  key: string;
  name: string;
  rows: ChannelRow[];
};

export function groupChannelsByAccount(
  channels: ChannelRow[],
  accounts: AccountRow[],
): GenerateModelChannelGroup[] {
  const groups = new Map<string, GenerateModelChannelGroup>();
  for (const { account } of accounts) {
    const key = `account:${account.id}`;
    groups.set(key, { key, name: account.name || `上游账户 ${account.id}`, rows: [] });
  }
  groups.set("direct", { key: "direct", name: "直连供应商", rows: [] });

  for (const row of channels) {
    const accountID = row.channel.account_id;
    const key = accountID == null ? "direct" : `account:${accountID}`;
    let group = groups.get(key);
    if (!group) {
      group = { key, name: `未找到关联账户（ID ${accountID}）`, rows: [] };
      groups.set(key, group);
    }
    group.rows.push(row);
  }

  return [...groups.values()].filter((group) => group.rows.length > 0);
}
