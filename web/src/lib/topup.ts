// Automatic top-up limits (DEC-285), in whole dollars. The server checks the
// same rules (database.ValidateAutoTopUp); this only gives a clear message first.

/** Returns what is wrong with the owner's numbers, or null when they are fine. */
export function topUpProblem(below: number, amount: number, cap: number): string | null {
  if (![below, amount, cap].every((n) => Number.isInteger(n))) return "Use whole dollars, like 20.";
  if (below < 1 || below > 500) return "The low balance must be between $1 and $500.";
  if (amount < 10 || amount > 1000) return "Each top-up must be between $10 and $1,000.";
  if (below >= amount) return "Each top-up must be more than the low balance, so it lifts you above it.";
  if (cap < amount || cap > 5000) return "The monthly limit must be at least one top-up and at most $5,000.";
  return null;
}
