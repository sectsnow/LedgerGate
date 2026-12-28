import assert from "node:assert/strict";
import test from "node:test";
import { emptyRequestHistoryFilters, nextHistorySnapshot, requestHistoryParams, requestHistoryPolling, requestOptionHeight, requestOptions, requestOptionWindow } from "../src/requestHistoryFilters.ts";

test("recent pages request all options alongside each list refresh and preserve exact values", () => {
  const filters = { ...emptyRequestHistoryFilters, model: " m/1 + 试 " };
  const recent = requestHistoryParams(false, 2, " query ", "", filters, { range: "24h" });
  assert.equal(recent.get("match"), "exact");
  assert.equal(recent.get("include_options"), "1");
  assert.equal(recent.get("q"), " query ");
  assert.equal(recent.get("model"), filters.model);
  assert.equal(recent.get("range"), "24h");
  assert.equal(recent.get("page"), "2");
  assert.equal(requestHistoryPolling(false, 2, "", "", filters), true);
  const history = requestHistoryParams(true, 1, "", "", filters, { start: "2026-12-01", end: "2026-12-10" });
  assert.equal(history.has("include_options"), false);
  assert.equal(history.get("match"), "exact");
  assert.equal(history.get("end"), "2026-12-10");
});

test("overview links find complete IDs across dates through history fallback until a filter changes", () => {
  const id = "req_01234567890123456789";
  for (const history of [false, true]) {
    const params = linked => requestHistoryParams(history, 1, id, "", emptyRequestHistoryFilters, { range: "24h" }, linked);
    assert.equal(params(true).has("match"), false);
    assert.equal(params(false).get("match"), "exact");
    assert.equal(params(false).get("range"), "24h");
  }
});

test("history polling pauses for each filter and any page beyond the first", () => {
  const enabled = (filters, query = "", state = "", page = 1) => requestHistoryPolling(true, page, query, state, filters);
  assert.equal(enabled(emptyRequestHistoryFilters), true);
  for (const name of Object.keys(emptyRequestHistoryFilters)) {
    assert.equal(enabled({ ...emptyRequestHistoryFilters, [name]: "selected" }), false, name);
  }
  assert.equal(enabled(emptyRequestHistoryFilters, "query"), false);
  assert.equal(enabled(emptyRequestHistoryFilters, "", "completed"), false);
  assert.equal(enabled(emptyRequestHistoryFilters, "", "", 2), false);
});

test("history options follow new and expired rows without rescanning unchanged pages", () => {
  const page = { items: [{ id: 72 }, { id: 71 }], total: 70, oldest_id: 1 };
  const initial = nextHistorySnapshot(null, "today", page, true, 1000);
  assert.ok(initial);
  assert.equal(nextHistorySnapshot(initial, "today", page, true, 3000), null);
  assert.ok(nextHistorySnapshot(initial, "today", { ...page, oldest_id: 2 }, true, 3000));
  assert.ok(nextHistorySnapshot(initial, "today", { ...page, total: 69 }, true, 3000));
  const changed = { items: [{ id: 3 }, { id: 2 }], total: 70 };
  const refreshed = nextHistorySnapshot(initial, "today", changed, true, 3000);
  assert.ok(refreshed);
  assert.equal(nextHistorySnapshot(refreshed, "today", page, true, 5000), null);
  assert.ok(nextHistorySnapshot(refreshed, "today", page, true, 13000));
  assert.equal(nextHistorySnapshot(refreshed, "today", page, false, 13000), null);
  assert.ok(nextHistorySnapshot(refreshed, "manual-refresh", page, false, 5000));
});

test("large request filters keep every option reachable with a bounded render window", () => {
  const values = Array.from({ length: 100_000 }, (_, i) => "req_" + String(i).padStart(20, "0"));
  const all = requestOptions(values, "", "");
  assert.equal(all.length, 100_001);
  assert.equal(all[0], "");
  for (const index of [0, 1, 1234, 50_000, 99_993, 100_000]) {
    const { start, end } = requestOptionWindow(all.length, index * requestOptionHeight);
    assert.ok(end - start <= 15 && start <= index && index < end);
    assert.equal(all.slice(start, end)[index - start], index === 0 ? "" : values[index - 1]);
  }
  assert.deepEqual(requestOptions(values, "", values.at(-1).toUpperCase()), [values.at(-1)]);
  assert.deepEqual(requestOptions(values, "", "none"), []);
  assert.deepEqual(requestOptionWindow(0, 99999), { start: 0, end: 0 });
  assert.deepEqual(requestOptionWindow(1, 99999), { start: 0, end: 1 });
  assert.deepEqual(requestOptions(["a"], " m/1 + 试 ", " M/1"), [" m/1 + 试 "]);
  assert.deepEqual(requestOptions(["a"], "a", ""), ["", "a"]);
});
