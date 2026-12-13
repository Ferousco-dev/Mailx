// Decides what a session change means for the cached account. Kept apart
// from the browser code so it can be tested with plain Node.

/**
 * Returns true when the cached account must be dropped: sign-out, or a
 * different person signing in. A token renewal for the same person, or the
 * first sign-in of the page while the account is still loading, keeps it.
 */
export function identityChanged(next: string | null, prev: string | null, haveAccount: boolean): boolean {
  if (next === null) return true;
  if (next === prev) return false;
  return !(prev === null && !haveAccount);
}
