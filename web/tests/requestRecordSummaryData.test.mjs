import assert from "node:assert/strict";
import test from "node:test";
import { requestRecordDatePresets, requestRecordDistributionRows, requestRecordGranularity, requestRecordRangeParams, requestRecordTrendPoints } from "../src/requestRecordSummaryData.ts";

test("request record date presets follow Beijing calendar dates", () => {
  const presets = requestRecordDatePresets(new Date("2026-12-22T04:00:00Z"));

  assert.deepEqual(presets.map(({ label, range }) => [label, range.start, range.end]), [
    ["今天", "2026-12-22", "2026-12-22"],
    ["昨天", "2026-12-21", "2026-12-21"],
    ["近24小时", "", ""],
    ["近7天", "2026-12-16", "2026-12-22"],
    ["近14天", "2026-12-09", "2026-12-22"],
    ["近30天", "2026-11-23", "2026-12-22"],
    ["本月", "2026-12-01", "2026-12-22"],
    ["上月", "2026-11-01", "2026-11-30"],
  ]);
  assert.deepEqual(requestRecordRangeParams(presets[2].range), { range: "24h" });
  assert.deepEqual(requestRecordRangeParams(presets[3].range), { start: "2026-12-16", end: "2026-12-22" });
});

test("request record granularity keeps rolling 24 hours hourly", () => {
  assert.equal(requestRecordGranularity({ start: "", end: "", rolling24h: true }), "hour");
  assert.equal(requestRecordGranularity({ start: "2026-12-16", end: "2026-12-22" }), "hour");
  assert.equal(requestRecordGranularity({ start: "2026-12-15", end: "2026-12-22" }), "day");
});

test("request record trends fill missing time buckets with zeroes", () => {
  const start = Date.UTC(2026, 11, 22) / 1000;
  const points = requestRecordTrendPoints({
    start,
    step: 3600,
    buckets: 4,
    series: [{ at: start + 7200, requests: 3, errors: 1, input_tokens: 10, output_tokens: 5, cost_micros: 20, cost_unknown_requests: 0, cost_partial_requests: 0, duration_ms: 1200 }],
    models: [],
    channels: [],
    protocols: [],
    protocols_retention_days: 7,
    protocols_limit: 5000,
  });

  assert.equal(points.length, 4);
  assert.deepEqual(points.map(point => point.requests), [0, 0, 3, 0]);
  assert.deepEqual(points.map(point => point.output_tokens), [0, 0, 5, 0]);
});

test("request distributions select the top five for the chosen metric", () => {
  const items = Array.from({ length: 6 }, (_, index) => ({
    id: `model-${index + 1}`,
    name: `Model ${index + 1}`,
    requests: 1,
    tokens: (6 - index) * 100,
    cost_micros: (index + 1) * 100,
    cost_unknown_requests: 0,
    cost_partial_requests: 0,
  }));

  assert.deepEqual(requestRecordDistributionRows(items, "tokens").map(item => item.id), ["model-1", "model-2", "model-3", "model-4", "model-5"]);
  assert.deepEqual(requestRecordDistributionRows(items, "cost").map(item => item.id), ["model-6", "model-5", "model-4", "model-3", "model-2"]);
});
