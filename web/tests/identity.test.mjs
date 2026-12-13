import { test } from "node:test";
import assert from "node:assert/strict";
import { identityChanged } from "../src/lib/identity.ts";

test("renewal for the same person keeps the account", () => {
  assert.equal(identityChanged("a", "a", true), false);
});

test("renewal during the first account load keeps the load", () => {
  // Page reload: no one known yet, /v1/me is loading, refresh installs a session.
  assert.equal(identityChanged("a", null, false), false);
});

test("sign-out drops the account", () => {
  assert.equal(identityChanged(null, "a", true), true);
  assert.equal(identityChanged(null, "a", false), true);
});

test("a different person drops the account", () => {
  assert.equal(identityChanged("b", "a", true), true);
  assert.equal(identityChanged("b", "a", false), true);
});

test("a new person while an account is still cached drops it", () => {
  assert.equal(identityChanged("b", null, true), true);
});
