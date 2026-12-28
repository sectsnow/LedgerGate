import assert from "node:assert/strict";
import test from "node:test";
import { groupChannelsByAccount } from "../src/generateModelChannels.ts";
import { selectionCheckboxState, toggleSelectedIDs } from "../src/channelSelection.ts";

const channelRow = (id, accountID, enabled = true) => ({
  channel: { id, account_id: accountID, enabled },
});

test("model generation groups by account ID and retains direct or missing-account channels", () => {
  const groups = groupChannelsByAccount(
    [
      channelRow(5, 90),
      channelRow(3, 11),
      channelRow(1, 10),
      channelRow(2, 10, false),
      channelRow(4, null),
    ],
    [
      { account: { id: 10, name: "Same name" } },
      { account: { id: 11, name: "Same name" } },
      { account: { id: 12, name: "Empty account" } },
    ],
  );

  assert.deepEqual(groups.map(({ key, name, rows }) => [key, name, rows.map(({ channel }) => channel.id)]), [
    ["account:10", "Same name", [1, 2]],
    ["account:11", "Same name", [3]],
    ["direct", "直连供应商", [4]],
    ["account:90", "未找到关联账户（ID 90）", [5]],
  ]);
});

test("selecting an account adds its channels after previously picked channels", () => {
  assert.deepEqual(toggleSelectedIDs([4, 2], [1, 2, 3], true), [4, 2, 1, 3]);
  assert.deepEqual(toggleSelectedIDs([4, 2, 1, 3], [1, 2, 3], false), [4]);
});

test("group and global selection report complete, partial and empty states", () => {
  const selected = toggleSelectedIDs([], [1, 2], true);
  assert.deepEqual(selectionCheckboxState(2, 2), { checked: true, indeterminate: false });
  const partial = toggleSelectedIDs(selected, [1], false);
  assert.deepEqual(partial, [2]);
  assert.deepEqual(selectionCheckboxState(partial.length, 2), { checked: false, indeterminate: true });
  assert.deepEqual(selectionCheckboxState(0, 0), { checked: false, indeterminate: false });
  assert.deepEqual(toggleSelectedIDs(partial, [2, 3], false), []);
});
