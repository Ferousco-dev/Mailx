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
const failRevoke = new Set(); // tokens whose revoke gets a 500
let nextToken = "R2";
let refreshMode = "ok"; // "ok", "503", or "drop" (connection lost after the server may have rotated)
let releaseRefresh;
globalThis.fetch = async (url, init) => {
  const body = init?.body ? JSON.parse(init.body) : {};
  const ok = (data) => ({ ok: true, status: 200, headers: new Headers({ "content-type": "application/json" }), json: async () => data, text: async () => JSON.stringify(data) });
  if (url.endsWith("/v1/auth/refresh")) {
    // The server rotates R1 to R2, but the answer arrives late.
    await new Promise((r) => (releaseRefresh = r));
    if (refreshMode === "503") return { ok: false, status: 503, headers: new Headers({ "content-type": "application/json" }), json: async () => ({}), text: async () => "{}" };
    if (refreshMode === "drop") throw new TypeError("Failed to fetch");
    return ok({ human: { id: "h1", name: "A", email: "a@example.com" }, access_token: "acc", refresh_token: nextToken });
  }
  if (url.endsWith("/v1/auth/logout")) {
    if (failRevoke.has(body.refresh_token)) {
      return { ok: false, status: 500, headers: new Headers({ "content-type": "application/json" }), json: async () => ({}), text: async () => "{}" };
    }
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
  assert.equal(await out.then(() => true), true);
  assert.equal(session.currentHuman(), null);
  assert.equal(store.get("mailx.refresh"), undefined);
});

test("logout reports failure when the rotated token could not be revoked", async () => {
  store.set("mailx.refresh", "R3");
  nextToken = "R4";
  failRevoke.add("R4"); // the server can't be told to end R4, both tries
  const restoring = session.restore();
  const out = session.logOut();
  await new Promise((r) => setTimeout(r, 10));
  releaseRefresh();
  assert.equal(await out, false, "R3 was revoked but R4 may still be live: logout is incomplete");
  assert.equal(await restoring, false);
  assert.ok(revoked.includes("R3"));
  assert.ok(!revoked.includes("R4"));
  assert.equal(session.currentHuman(), null, "the tab is still signed out");
});

test("an earlier refresh with no clear answer makes sign-out incomplete", async () => {
  store.set("mailx.refresh", "R5");
  refreshMode = "503"; // the server may have rotated R5 before failing
  const restoring = session.restore();
  await new Promise((r) => setTimeout(r, 10));
  releaseRefresh();
  assert.equal(await restoring, false);
  assert.equal(store.get("mailx.refresh"), "R5", "an unclear failure keeps the token");
  assert.equal(await session.logOut(), false, "R5 is revoked, but a rotated token this tab never saw may be live");
  assert.ok(revoked.includes("R5"));
});

test("a refresh that loses its connection during sign-out makes it incomplete", async () => {
  store.set("mailx.refresh", "R6");
  refreshMode = "drop";
  const restoring = session.restore();
  const out = session.logOut();
  await new Promise((r) => setTimeout(r, 10));
  releaseRefresh();
  assert.equal(await out, false);
  assert.equal(await restoring, false);
});

test("a clean sign-out after those still reports success", async () => {
  store.set("mailx.refresh", "R7");
  refreshMode = "ok";
  assert.equal(await session.logOut(), true);
});
