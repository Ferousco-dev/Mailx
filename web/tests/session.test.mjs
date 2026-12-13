import { test } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";

// The app's imports leave off ".ts" (Vite adds it); do the same here.
registerHooks({
  resolve(spec, ctx, next) {
    try {
      return next(spec, ctx);
    } catch (e) {
      if (spec.startsWith(".")) return next(spec + ".ts", ctx);
      throw e;
    }
  },
});

// A tab's storage and a fake server.
const store = new Map();
globalThis.sessionStorage = {
  getItem: (k) => store.get(k) ?? null,
  setItem: (k, v) => store.set(k, String(v)),
  removeItem: (k) => store.delete(k),
};
const revoked = [];
let releaseRefresh;
globalThis.fetch = async (url, init) => {
  const body = init?.body ? JSON.parse(init.body) : {};
  const ok = (data) => ({ ok: true, status: 200, headers: new Headers({ "content-type": "application/json" }), json: async () => data, text: async () => JSON.stringify(data) });
  if (url.endsWith("/v1/auth/refresh")) {
    // The server rotates R1 to R2, but the answer arrives late.
    await new Promise((r) => (releaseRefresh = r));
    return ok({ human: { id: "h1", name: "A", email: "a@example.com" }, access_token: "acc", refresh_token: "R2" });
  }
  if (url.endsWith("/v1/auth/logout")) {
    revoked.push(body.refresh_token);
    return { ok: true, status: 204, headers: new Headers(), json: async () => ({}), text: async () => "" };
  }
  throw new Error("unexpected " + url);
};

const session = await import("../src/lib/session.ts");

test("logout during a refresh revokes the rotated token before it finishes", async () => {
  store.set("mailx.refresh", "R1");
  const restoring = session.restore(); // refresh with R1 is now in flight
  let loggedOut = false;
  const out = session.logOut().then(() => (loggedOut = true));
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(loggedOut, false, "logout must wait for the pending refresh");
  releaseRefresh();
  await out;
  assert.equal(await restoring, false, "the late refresh must not sign the tab in");
  assert.ok(revoked.includes("R2"), "the rotated token R2 must be revoked");
  assert.equal(session.currentHuman(), null);
  assert.equal(store.get("mailx.refresh"), undefined);
});
