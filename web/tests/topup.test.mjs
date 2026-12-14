import { test } from "node:test";
import assert from "node:assert/strict";
import { topUpProblem } from "../src/lib/topup.ts";

// Same limits as the server (database.ValidateAutoTopUp).
test("accepts the defaults and the edges", () => {
  for (const v of [[5, 20, 100], [1, 10, 10], [500, 1000, 5000], [9, 10, 10]]) assert.equal(topUpProblem(...v), null, v.join(","));
});

test("refuses what the server refuses", () => {
  for (const v of [[0, 20, 100], [501, 1000, 5000], [5, 9, 100], [5, 1001, 5000], [20, 20, 100], [5, 20, 19], [5, 20, 5001], [5.5, 20, 100], [NaN, 20, 100]]) {
    assert.ok(topUpProblem(...v), v.join(","));
  }
});
