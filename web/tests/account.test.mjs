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

const store = new Map();
globalThis.sessionStorage = { getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, String(v)), removeItem: (k) => store.delete(k) };
globalThis.localStorage = globalThis.sessionStorage;

const json = (status, data) => ({ ok: status < 400, status, headers: new Headers({ "content-type": "application/json" }), text: async () => JSON.stringify(data) });
let refreshes = 0;
let meCalls = 0;
globalThis.fetch = async (url, init) => {
  const auth = init?.headers?.Authorization ?? init?.headers?.authorization ?? "";
  if (url.endsWith("/v1/auth/refresh")) {
    refreshes++;
    return json(200, { human: { id: "a", name: "A", email: "a@example.com" }, access_token: `acc${refreshes}`, refresh_token: `R${refreshes + 1}` });
  }
  if (url.endsWith("/v1/me")) {
    meCalls++;
    // The first access token has expired by the time /v1/me is asked.
    if (auth === "Bearer acc1") return json(401, { code: "invalid_access_token", message: "expired" });
    return json(200, { id: "a", name: "A", email: "a@example.com", email_verified_at: null, organizations: [{ id: "o1", name: "Acme" }] });
  }
  throw new Error("unexpected " + url);
};

const session = await import("../src/lib/session.ts");
const account = await import("../src/lib/account.ts");

test("a renewal for the same person during the account load keeps the load", async () => {
  store.set("mailx.refresh", "R1");
  assert.equal(await session.restore(), true); // signed in as "a" with acc1
  const me = await account.loadMe(); // 401 on acc1, refresh as "a" again, retry
  assert.equal(me.id, "a");
  assert.equal(meCalls, 2, "the load was retried after the renewal");
  assert.equal(refreshes, 2, "the 401 triggered one renewal");
  assert.equal(account.currentOrg()?.id, "o1");
});
