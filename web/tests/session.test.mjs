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
let nextAccess = "acc";
let refreshMode = "ok"; // "ok", "503", or "drop" (connection lost after the server may have rotated)
let releaseRefresh;
let refreshCalls = 0;
let customHandler = null;
globalThis.fetch = async (url, init) => {
  if (customHandler) return customHandler(url, init);
  const body = init?.body ? JSON.parse(init.body) : {};
  const ok = (data) => ({ ok: true, status: 200, headers: new Headers({ "content-type": "application/json" }), json: async () => data, text: async () => JSON.stringify(data) });
  if (url.endsWith("/v1/auth/refresh")) {
    refreshCalls++;
    // The server rotates R1 to R2, but the answer arrives late.
    await new Promise((r) => (releaseRefresh = r));
    if (refreshMode === "503") return { ok: false, status: 503, headers: new Headers({ "content-type": "application/json" }), json: async () => ({}), text: async () => "{}" };
    if (refreshMode === "drop") throw new TypeError("Failed to fetch");
    return ok({ human: { id: "h1", name: "A", email: "a@example.com" }, access_token: nextAccess, refresh_token: nextToken });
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

test("staggered 401s on concurrent authed() calls rotate only once and both succeed", async () => {
  const ok = (data) => ({ ok: true, status: 200, headers: new Headers({ "content-type": "application/json" }), json: async () => data, text: async () => JSON.stringify(data) });
  const unauth = () => ({ ok: false, status: 401, headers: new Headers({ "content-type": "application/json" }), json: async () => ({ error: { code: "expired", message: "expired" } }), text: async () => JSON.stringify({ error: { code: "expired", message: "expired" } }) });

  let liveAccess = "T1";
  let rotations = 0;
  let releaseSecond401;
  customHandler = async (url, init) => {
    const auth = init?.headers?.Authorization ?? "";
    if (url.endsWith("/v1/auth/login")) {
      return ok({ human: { id: "h1", name: "A", email: "a@example.com" }, access_token: "T1", refresh_token: "R1" });
    }
    if (url.endsWith("/v1/auth/refresh")) {
      rotations++;
      liveAccess = `T${rotations + 1}`;
      return ok({ human: { id: "h1", name: "A", email: "a@example.com" }, access_token: liveAccess, refresh_token: `R${rotations + 1}` });
    }
    if (url.endsWith("/v1/first")) {
      if (auth === "Bearer T1") return unauth();
      if (auth === `Bearer ${liveAccess}`) return ok({ which: 1 });
      return unauth();
    }
    if (url.endsWith("/v1/second")) {
      if (auth === "Bearer T1") {
        // Staggered 401 arrives AFTER first request already refreshed to T2.
        await new Promise((r) => (releaseSecond401 = r));
        return unauth();
      }
      if (auth === `Bearer ${liveAccess}`) return ok({ which: 2 });
      return unauth();
    }
    if (url.endsWith("/v1/auth/logout")) return { ok: true, status: 204, headers: new Headers(), json: async () => ({}), text: async () => "" };
    throw new Error("unexpected " + url);
  };
  try {
    await session.logIn("a@example.com", "pw");
    const p1 = session.authed("/v1/first");
    const p2 = session.authed("/v1/second");
    const r1 = await p1;
    assert.deepEqual(r1, { which: 1 });
    assert.equal(rotations, 1);
    // Now release the staggered 401 for p2: it must NOT trigger a 2nd refresh!
    releaseSecond401();
    const r2 = await p2;
    assert.deepEqual(r2, { which: 2 });
    assert.equal(rotations, 1, "staggered 401 must reuse the fresh token without rotating again");
    await session.logOut();
  } finally {
    customHandler = null;
  }
});

test("authed() never replays a pre-logout request under a newly logged-in user", async () => {
  const ok = (data) => ({ ok: true, status: 200, headers: new Headers({ "content-type": "application/json" }), json: async () => data, text: async () => JSON.stringify(data) });
  const unauth = () => ({ ok: false, status: 401, headers: new Headers({ "content-type": "application/json" }), json: async () => ({ error: { code: "expired", message: "expired" } }), text: async () => JSON.stringify({ error: { code: "expired", message: "expired" } }) });

  let releaseUserAReq;
  const userBCalls = [];
  customHandler = async (url, init) => {
    const auth = init?.headers?.Authorization ?? "";
    const body = init?.body ? JSON.parse(init.body) : {};
    if (url.endsWith("/v1/auth/login")) {
      if (body.email === "a@example.com") return ok({ human: { id: "hA", name: "A", email: "a@example.com" }, access_token: "TA", refresh_token: "RA" });
      return ok({ human: { id: "hB", name: "B", email: "b@example.com" }, access_token: "TB", refresh_token: "RB" });
    }
    if (url.endsWith("/v1/auth/refresh")) {
      return ok({ human: { id: "hB", name: "B", email: "b@example.com" }, access_token: "TB2", refresh_token: "RB2" });
    }
    if (url.endsWith("/v1/orgs")) {
      if (auth === "Bearer TA") {
        await new Promise((r) => (releaseUserAReq = r));
        return unauth();
      }
      userBCalls.push({ url, auth });
      return ok({ ok: true });
    }
    if (url.endsWith("/v1/auth/logout")) return { ok: true, status: 204, headers: new Headers(), json: async () => ({}), text: async () => "" };
    throw new Error("unexpected " + url);
  };
  try {
    await session.logIn("a@example.com", "pw");
    const reqA = session.authed("/v1/orgs", { method: "POST", body: { name: "A-org" } });
    await new Promise((r) => setTimeout(r, 10));
    await session.logOut();
    await session.logIn("b@example.com", "pw");
    releaseUserAReq();
    await assert.rejects(reqA, (e) => e.status === 401);
    assert.equal(userBCalls.length, 0, "User A's in-flight request must never replay with User B's token");
    await session.logOut();
  } finally {
    customHandler = null;
  }
});
