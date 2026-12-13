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

export async function signUp(name: string, email: string, password: string) {
  set(await request<SessionResponse>("/v1/auth/signup", { method: "POST", body: { name, email, password } }));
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

export async function startOAuth(provider: "github", next: string) {
  const { authorization_url } = await request<{ authorization_url: string }>(`/v1/auth/oauth/${provider}/start`);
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
  refreshing = request<SessionResponse>("/v1/auth/refresh", { method: "POST", body: { refresh_token: token } })
    .then((s) => {
      set(s);
      return true;
    })
    .catch(() => {
      set(null);
      return false;
    })
    .finally(() => {
      refreshing = null;
    });
  return refreshing;
}

export async function logOut() {
  let token: string | null = null;
  try {
    token = sessionStorage.getItem(REFRESH_KEY);
  } catch {
    token = null;
  }
  set(null);
  if (token) await request("/v1/auth/logout", { method: "POST", body: { refresh_token: token } }).catch(() => undefined);
}

/** An authenticated call; on an expired access token it refreshes once. */
export async function authed<T>(path: string, opts: { method?: string; body?: unknown; org?: string } = {}): Promise<T> {
  if (!access && !(await restore())) throw new ApiError(401, "signed_out", "Please sign in again.");
  try {
    return await request<T>(path, { ...opts, token: access });
  } catch (e) {
    if (!(e instanceof ApiError) || e.status !== 401) throw e;
    access = null;
    if (!(await restore())) throw e;
    return request<T>(path, { ...opts, token: access });
  }
}

// Password reset and email confirmation. None of these need a session.
export function forgotPassword(email: string) {
  return request("/v1/auth/forgot-password", { method: "POST", body: { email } });
}

export function resetPassword(token: string, password: string) {
  return request("/v1/auth/reset-password", { method: "POST", body: { token, new_password: password, confirm_password: password } });
}

export function verifyEmail(token: string) {
  return request("/v1/auth/verify-email", { method: "POST", body: { token } });
}

export function resendVerification(email: string) {
  return request("/v1/auth/resend-verification", { method: "POST", body: { email } });
}
