import assert from "node:assert/strict";
import test from "node:test";
import { requestCostTooltip, requestRecordTooltipPosition, requestTokenTooltip } from "../src/requestRecordTooltip.ts";

const request = {
  state: "finished",
  metrics_version: 3,
  usage_recorded: true,
  usage_warning: "",
  input_tokens: 28,
  output_tokens: 5,
  cache_read_recorded: false,
  cache_read_tokens: 0,
  cache_write_recorded: true,
  cache_write_tokens: 2,
  cost_status: "partial",
  cost_micros: 1200,
  cost_warning: "部分尝试费用未知",
  cost_detail: {
    base_cost_micros: 1000,
    multiplier: 1.2,
    source: "manual",
    tier: "标准",
  },
};

test("request token tooltip distinguishes unreported cache usage from zero", () => {
  assert.deepEqual(requestTokenTooltip(request), {
    input: "28", output: "5", cacheRead: "未提供", cacheWrite: "2",
    cacheReadRecorded: false, cacheWriteRecorded: true, total: "33",
  });
  assert.equal(requestTokenTooltip({ ...request, cache_read_recorded: true }).cacheRead, "0");
  assert.equal(requestTokenTooltip({ ...request, state: "running", usage_recorded: false }).total, "等待用量");
});

test("request cost tooltip preserves partial totals and pricing context", () => {
  assert.deepEqual(requestCostTooltip(request), {
    label: "已知费用小计", total: "$0.001200",
    detail: { base: "$0.001000", multiplier: "1.2×", source: "手动价格", tier: "标准", model: undefined },
    warning: "部分尝试费用未知",
  });
  assert.equal(requestCostTooltip({ ...request, cost_status: "unknown", cost_micros: 0 }).total, "未知");
  assert.equal(requestCostTooltip({ ...request, cost_detail: { ...request.cost_detail, multiplier: 0 } }).detail.multiplier, "0×");
});

test("request detail tooltip chooses the open side and stays inside the viewport", () => {
  assert.deepEqual(requestRecordTooltipPosition(
    { left: 300, right: 320, top: 90, height: 18 },
    { width: 240, height: 80 },
    { width: 500, height: 200 },
  ), { left: 52, top: 59, side: "left" });
  assert.deepEqual(requestRecordTooltipPosition(
    { left: 20, right: 40, top: 0, height: 18 },
    { width: 180, height: 90 },
    { width: 400, height: 180 },
  ), { left: 48, top: 8, side: "right" });
});
