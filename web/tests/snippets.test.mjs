import { test } from "node:test";
import assert from "node:assert/strict";
import { SNIPPETS } from "../src/landing/snippets.ts";

// Every language must send the same email to the same endpoint, read the key
// from MAILX_API_KEY (never a key pasted into code) and use only built-ins.
test("every snippet sends the same request", () => {
  assert.ok(SNIPPETS.length >= 8);
  for (const s of SNIPPETS) {
    for (const want of ["MAILX_API_URL", "MAILX_API_KEY", "/v1/emails", "Bearer", "hi@yourapp.com", "ada@example.com", "Your sign-in code", "482913"]) {
      assert.ok(s.code.includes(want), `${s.label} is missing ${want}`);
    }
    // C#'s PostAsJsonAsync sets the JSON content type itself.
    assert.ok(s.code.includes("application/json") || s.code.includes("PostAsJsonAsync"), `${s.label} must send JSON`);
    assert.doesNotMatch(s.code, /mx_[A-Za-z0-9]/, `${s.label} must not contain a real-looking key`);
    assert.doesNotMatch(s.code, /require\("(axios|node-fetch|requests)"\)|import requests|from "axios"/, `${s.label} must use built-ins only`);
  }
  assert.equal(new Set(SNIPPETS.map((s) => s.id)).size, SNIPPETS.length);
});
