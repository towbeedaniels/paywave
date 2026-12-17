// Money utilities for Paywave. All amounts are integer kobo at rest.
// ₦1 = 100 kobo. Never use floats for money.

/** Format integer kobo as a Naira string, e.g. 250000 -> "₦2,500.00" */
export function formatNaira(kobo: number): string {
  const naira = kobo / 100;
  return `₦${naira.toLocaleString("en-NG", {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  })}`;
}

/** Format integer kobo as a plain Naira string without the symbol */
export function formatNairaPlain(kobo: number): string {
  const naira = kobo / 100;
  return naira.toLocaleString("en-NG", {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  });
}

/** Parse a Naira string input from the user into integer kobo.
 * Rejects anything that isn't a clean numeric value (no floats beyond 2 dp). */
export function parseNairaToKobo(value: string): { kobo: number; error?: string } {
  const trimmed = value.trim().replace(/,/g, "");
  if (trimmed === "") {
    return { kobo: 0, error: "Amount is required" };
  }

  // Must be a valid number with at most 2 decimal places
  const match = trimmed.match(/^(\d+)(?:\.(\d{1,2}))?$/);
  if (!match) {
    return { kobo: 0, error: "Enter a valid amount (e.g. 2500.00)" };
  }

  const nairaPart = match[1];
  const koboPart = match[2] ?? "0";
  const paddedKobo = koboPart.padEnd(2, "0").slice(0, 2);

  const kobo = BigInt(nairaPart) * BigInt(100) + BigInt(paddedKobo);
  if (kobo <= BigInt(0)) {
    return { kobo: 0, error: "Amount must be greater than zero" };
  }

  return { kobo: Number(kobo) };
}

/** Convert kobo to a decimal Naira number for display only (never for computation) */
export function koboToNaira(kobo: number): number {
  return kobo / 100;
}
