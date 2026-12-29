import test from "node:test";
import assert from "node:assert/strict";
import { analysisSelection } from "../src/analysisPeriod.ts";
import { cnySubtotal, requestYuan, yuan } from "../src/cny.ts";
import { requestRecordDistributionRows, requestRecordTrendPoints } from "../src/requestRecordSummaryData.ts";
import { requestTrendFormat, requestTrendValue } from "../src/requestTrendData.ts";

test("人民币费用区分未换算、免费和部分折算", () => {
  assert.equal(yuan(null), "—");
  assert.equal(requestYuan({}), "");
  assert.equal(requestYuan({ cny_micros: 0 }), " ≈ ¥0.00");
  assert.equal(requestYuan({ cny_micros: 123, cny_partial: true }), " ≈ ¥0.000123（部分）");
  assert.equal(requestTrendFormat("cny", 1), "¥0.000001");
  const points = requestRecordTrendPoints({ start: 0, step: 3600, buckets: 3, series: [
    { at: 0, requests: 1 }, { at: 3600, requests: 1, cny_micros: 0, cny_known: 1 },
  ] });
  assert.deepEqual(points.map(row => requestTrendValue(row, "cny_micros")), [null, 0, 0]);
});

test("人民币时段合计保留完整与部分覆盖，排行独立于美元和 Token", () => {
  const day = { date: "2026-01-02", requests: 2, errors: 0, input_tokens: 1, output_tokens: 2, cost_unknown_requests: 0 };
  const activity = [
    { ...day, id: "a", tokens: 10, cost_micros: 900, cny_micros: 900, cny_known: 1, cny_partial: 1 },
    { ...day, id: "b", tokens: 5, cost_micros: 500, cny_micros: 3500, cny_known: 2 },
    { ...day, id: "legacy", tokens: 30, cost_micros: 10000 },
  ];
  const { totals } = analysisSelection({ activity }, 7, Date.now());
  assert.equal(totals.cost_micros, 11400);
  assert.equal(cnySubtotal(totals, totals.requests), "约 ¥0.0044 · 已折算 3/6（含 1 次部分）");
  assert.deepEqual(requestRecordDistributionRows(activity, "cny").map(row => row.id), ["b", "a"]);
});
