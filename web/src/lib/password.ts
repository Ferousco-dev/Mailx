/** One password rule for every form. The server checks again (humanauth.CheckPassword). */
export const PASSWORD_HINT = "At least 8 characters, with a capital letter, a number and a symbol like _ @ or .";

/** The plain message to show, or null when the password is fine. */
export function passwordProblem(pw: string): string | null {
  if (new TextEncoder().encode(pw).length > 72) return "Use 72 characters or fewer.";
  const ok = [...pw].length >= 8 && /\p{Lu}/u.test(pw) && /\p{Nd}/u.test(pw) && /[^\p{L}\p{Nd}\s]/u.test(pw);
  return ok ? null : "Use at least 8 characters, with a capital letter, a number and a symbol like _ @ or .";
}
