/** One email-format check for every form. The server checks again (humanauth.ValidEmail). */
export const EMAIL_HINT = "Enter an email address like you@example.com.";

export function looksLikeEmail(value: string): boolean {
  return /^[^\s@]+@[^\s@.]+(\.[^\s@.]+)+$/.test(value.trim());
}
