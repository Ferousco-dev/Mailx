import { useEffect, useState } from "react";
import { ApiError } from "./api";
import { authed, currentHuman, onSessionChange } from "./session";
import { identityChanged } from "./identity";

// The signed-in person's account and the organization the app is acting for.

export type Org = { id: string; name: string };
export type Me = { id: string; name: string; email: string; avatar_url?: string | null; email_verified_at: string | null; email_verification_required?: boolean; mfa_enabled?: boolean; has_password?: boolean; organizations: Org[] };

const ORG_KEY = "mailx.org"; // which org was open last; an id, not a secret
let me: Me | null = null;
let loading: Promise<Me> | null = null;
let gen = 0; // bumped when the signed-in person changes
// Who the session belongs to, tracked apart from `me`: a renewal during the
// first account load (me still null) is the same person and must not
// discard that load.
let who: string | null = currentHuman()?.id ?? null;
const listeners = new Set<() => void>();
const emit = () => listeners.forEach((fn) => fn());

onSessionChange(() => {
  // A token renewal for the same person keeps the account. Sign-out or a
  // different sign-in drops it, and any load still in flight is ignored.
  const id = currentHuman()?.id ?? null;
  const changed = identityChanged(id, who, me !== null);
  who = id;
  if (!changed) return;
  gen++;
  me = null;
  loading = null;
  emit();
});

export function loadMe(force = false): Promise<Me> {
  if (me && !force) return Promise.resolve(me);
  if (loading && !force) return loading;
  const mine = gen;
  const p: Promise<Me> = authed<Me>("/v1/me")
    .then((m) => {
      if (mine !== gen) throw new ApiError(401, "signed_out", "Please sign in again.");
      me = { ...m, organizations: m.organizations ?? [] };
      emit();
      return me;
    })
    .finally(() => {
      if (loading === p) loading = null;
    });
  loading = p;
  return p;
}

export function currentOrg(): Org | null {
  if (!me || me.organizations.length === 0) return null;
  const saved = localStorage.getItem(ORG_KEY);
  return me.organizations.find((o) => o.id === saved) ?? me.organizations[0];
}

export function chooseOrg(id: string) {
  localStorage.setItem(ORG_KEY, id);
  emit();
}

export async function createOrg(name: string): Promise<Org> {
  const org = await authed<Org>("/v1/orgs", { method: "POST", body: { name } });
  chooseOrg(org.id);
  await loadMe(true);
  return org;
}

/** The account, kept fresh across the app. */
export function useMe(): { me: Me | null; error: string | null } {
  const [, bump] = useState(0);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    const fn = () => bump((n) => n + 1);
    listeners.add(fn);
    if (!me) loadMe().catch((e) => setError(e instanceof ApiError ? e.message : "Could not load your account."));
    return () => {
      listeners.delete(fn);
    };
  }, []);
  return { me, error };
}

/** A call to the tenant API as the current organization. */
export function orgApi<T>(path: string, opts: { method?: string; body?: unknown } = {}): Promise<T> {
  const org = currentOrg();
  if (!org) return Promise.reject(new ApiError(0, "no_org", "Create a workspace first."));
  return authed<T>(path, { ...opts, org: org.id });
}

/** Loads data from the API; reload() fetches again. */
export function useApi<T>(load: () => Promise<T>, deps: unknown[] = []) {
  const [state, setState] = useState<{ data: T | null; error: string | null; loading: boolean }>({ data: null, error: null, loading: true });
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let live = true;
    setState((s) => ({ ...s, loading: true, error: null }));
    load()
      .then((data) => live && setState({ data, error: null, loading: false }))
      .catch((e) => live && setState({ data: null, error: e instanceof ApiError ? e.message : "Something went wrong.", loading: false }));
    return () => {
      live = false;
    };
  }, [tick, ...deps]); // eslint-disable-line react-hooks/exhaustive-deps
  return { ...state, reload: () => setTick((n) => n + 1) };
}

/**
 * Whether the signed-in person owns the current workspace. Owners can change
 * webhooks, topics and the team; members can only look. The server enforces
 * this; the dashboard uses it to hide buttons that would only be refused.
 */
export function useIsOwner(): boolean | null {
  const { me } = useMe();
  const org = currentOrg()?.id ?? "";
  const { data } = useApi(
    () => (org ? authed<{ data: { human_id: string; role: string }[] }>(`/v1/orgs/${org}/members`) : Promise.resolve({ data: [] })),
    [org],
  );
  if (!data || !me) return null;
  return data.data.find((m) => m.human_id === me.id)?.role === "owner";
}
