import { ApiError, request } from "./api";

// The access token lives only in memory. The refresh token is kept in
// sessionStorage (this tab only, gone when it closes) so a reload during
// sign-in does not lose the session. RSK-057 tracks moving it to an
// httpOnly cookie.

export type Human = { id: string; name: string; email: string };
type SessionResponse = { human: Human; access_token: string; refresh_token: string };
export type MFAChallenge = { mfa_required: true; mfa_token: string; expires_at: string };

const REFRESH_KEY = "mailx.refresh";
let access: string | null = null;
let human: Human | null = null;
const listeners = new Set<() => void>();

function set(s: SessionResponse | null) {
  access = s?.access_token ?? null;
  human = s?.human ?? null;
  try {
    if (s) sessionStorage.setItem(REFRESH_KEY, s.refresh_token);
    else sessionStorage.removeItem(REFRESH_KEY);
  } catch {
    /* storage blocked: the session still works until reload */
  }
  listeners.forEach((fn) => fn());
}

export function currentHuman() {
  return human;
}

export function onSessionChange(fn: () => void) {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}

/** acceptTerms must be true: the server refuses to create an account without it. */
export async function signUp(name: string, email: string, password: string, acceptTerms: boolean) {
  set(await request<SessionResponse>("/v1/auth/signup", { method: "POST", body: { name, email, password, accept_terms: acceptTerms } }));
}

/** Returns an MFA challenge when the account has two-step sign-in on. */
export async function logIn(email: string, password: string): Promise<MFAChallenge | null> {
  const res = await request<SessionResponse | MFAChallenge>("/v1/auth/login", { method: "POST", body: { email, password } });
  if ("mfa_required" in res) return res;
  set(res);
  return null;
}

export async function verifyMFA(mfaToken: string, code: string) {
  set(await request<SessionResponse>("/v1/auth/mfa/verify", { method: "POST", body: { mfa_token: mfaToken, code } }));
}

// GitHub sign-in. The server's state is also kept in this tab, and the
// callback is only finished when the two match: a forged callback link
// opened in someone else's browser is refused here (RSK-046).
const OAUTH_KEY = "mailx.oauth";

export async function startOAuth(provider: "github", next: string, acceptTerms = false) {
  // From the sign-up page with the Terms box ticked, the server may create a new
  // account; from the login page it can only sign in to an existing one.
  const query = acceptTerms ? "?accept_terms=true" : "";
  const { authorization_url } = await request<{ authorization_url: string }>(`/v1/auth/oauth/${provider}/start${query}`);
  const state = new URL(authorization_url).searchParams.get("state");
  if (!state) throw new ApiError(0, "oauth", "Could not start GitHub sign-in. Try again.");
  sessionStorage.setItem(OAUTH_KEY, JSON.stringify({ state, next }));
  window.location.assign(authorization_url);
}

/** Finishes GitHub sign-in on the callback page. Returns where to go next. */
export async function finishOAuth(provider: "github", search: string): Promise<{ next: string; mfa: MFAChallenge | null }> {
  const saved = sessionStorage.getItem(OAUTH_KEY);
  sessionStorage.removeItem(OAUTH_KEY);
  const params = new URLSearchParams(search);
  const ours = saved ? (JSON.parse(saved) as { state: string; next: string }) : null;
  if (!ours || !params.get("state") || params.get("state") !== ours.state) {
    throw new ApiError(400, "oauth_state", "This sign-in link was not started here. Start again from the sign-in page.");
  }
  // No Referer: the server refuses a callback whose Referer is not GitHub.
  const res = await request<SessionResponse | MFAChallenge>(`/v1/auth/oauth/${provider}/callback${search}`, { noReferrer: true });
  if ("mfa_required" in res) return { next: ours.next, mfa: res };
  set(res);
  return { next: ours.next, mfa: null };
}

let refreshing: Promise<boolean> | null = null;
// Bumped on logout. A refresh that started before it must not sign the tab
// back in: it revokes the token it got instead.
let epoch = 0;
// Whether the token a late refresh got was revoked; logOut reports it.
let lateRevokeOk = true;
// A refresh that failed without a clear answer (network error, 5xx) may
// still have rotated the token on the server, to a token this tab never
// saw and so can't revoke. Until a later refresh settles it, sign-out
// can't promise the session is over.
let unsure = false;

// Only a refused token ends the session. A network error or a server
// outage keeps the refresh token so the next try can still use it.
function isDefinitive(e: unknown) {
  return e instanceof ApiError && e.status >= 400 && e.status < 500 && e.status !== 429;
}

/** Restores the session from the refresh token, once at a time. */
export function restore(): Promise<boolean> {
  if (access) return Promise.resolve(true);
  if (refreshing) return refreshing;
  let token: string | null = null;
  try {
    token = sessionStorage.getItem(REFRESH_KEY);
  } catch {
    token = null;
  }
  if (!token) return Promise.resolve(false);
  const started = epoch;
  refreshing = request<SessionResponse>("/v1/auth/refresh", { method: "POST", body: { refresh_token: token } })
    .then((s) => {
      if (started !== epoch) {
        // Logged out while this was in flight: end the token it just got.
        // logOut waits for this, so logout only finishes once it is revoked.
        return revoke(s.refresh_token).then((ok) => {
          if (!ok) lateRevokeOk = false;
          return false;
        });
      }
      unsure = false;
      set(s);
      return true;
    })
    .catch((e) => {
      if (isDefinitive(e)) {
        if (started === epoch) {
          unsure = false;
          set(null);
        }
      } else if (started === epoch) unsure = true;
      else lateRevokeOk = false; // logout is waiting on this one
      return false;
    })
    .finally(() => {
      refreshing = null;
    });
  return refreshing;
}

/** Ends a refresh token on the server; tries twice. True when it worked. */
async function revoke(token: string): Promise<boolean> {
  for (let i = 0; i < 2; i++) {
    try {
      await request("/v1/auth/logout", { method: "POST", body: { refresh_token: token } });
      return true;
    } catch (e) {
      if (isDefinitive(e)) return true; // already unusable on the server
    }
  }
  return false;
}

/**
 * Signs out. Local state is cleared at once; the promise settles only after
 * the server has ended the token, including one a refresh still in flight
 * rotated to. Resolves false when the server could not be reached: the tab
 * is signed out, but that token may live until it expires.
 */
export async function logOut(): Promise<boolean> {
  let token: string | null = null;
  try {
    token = sessionStorage.getItem(REFRESH_KEY);
  } catch {
    token = null;
  }
  const pending = refreshing;
  epoch++;
  lateRevokeOk = true;
  set(null);
  if (pending) await pending; // its handler revokes the rotated token
  const own = token ? await revoke(token) : true;
  const wasUnsure = unsure;
  unsure = false;
  return own && lateRevokeOk && !wasUnsure;
}

/** An authenticated call; on an expired access token it refreshes once. */
export async function authed<T>(path: string, opts: { method?: string; body?: unknown; org?: string } = {}): Promise<T> {
  const started = epoch;
  if (!access && !(await restore())) throw new ApiError(401, "signed_out", "Please sign in again.");
  if (started !== epoch || !access) throw new ApiError(401, "signed_out", "Please sign in again.");
  const used = access;
  try {
    return await request<T>(path, { ...opts, token: used });
  } catch (e) {
    if (!(e instanceof ApiError) || e.status !== 401) throw e;
    if (started !== epoch) throw e;
    if (access === used) access = null;
    if (!access && !(await restore())) throw e;
    if (started !== epoch || !access) throw e;
    return request<T>(path, { ...opts, token: access });
  }
}

// Password reset and email confirmation. None of these need a session.
export function forgotPassword(email: string) {
  return request("/v1/auth/forgot-password", { method: "POST", body: { email } });
}

/** A reset ends every session on the server, so this tab signs out too. */
export async function resetPassword(token: string, password: string) {
  await request("/v1/auth/reset-password", { method: "POST", body: { token, new_password: password, confirm_password: password } });
  epoch++;
  set(null);
}

export function verifyEmail(token: string) {
  return request("/v1/auth/verify-email", { method: "POST", body: { token } });
}

export function resendVerification(email: string) {
  return request("/v1/auth/resend-verification", { method: "POST", body: { email } });
}

/** Schedules account deletion in 30 days and clears this tab's session. */
export async function deleteAccount(email: string, password: string, code: string) {
  await authed("/v1/me/delete", { method: "POST", body: { email, password, code } });
  epoch++;
  set(null);
}

/** Cancels a pending account deletion using the single-use email link token. */
export function cancelDeletion(token: string) {
  return request("/v1/auth/cancel-deletion", { method: "POST", body: { token } });
}
