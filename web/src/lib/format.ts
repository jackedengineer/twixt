const time = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
const day = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short" });
const dayYear = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", year: "numeric" });

/** "14:02:09" today, "24 Dec, 14:02" this year, "24 Dec 2025" before that. */
export function when(iso: string, now = new Date()): string {
  const d = new Date(iso);
  if (d.toDateString() === now.toDateString()) return time.format(d);
  if (d.getFullYear() === now.getFullYear()) return `${day.format(d)}, ${time.format(d).slice(0, 5)}`;
  return dayYear.format(d);
}

/** The full, unambiguous time, for a tooltip. */
export function exact(iso: string): string {
  return new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "long" });
}

/** The gap between two moments: "12 ms", "4.2 s", "3 min", "2 h". */
export function gap(fromIso: string, toIso: string): string {
  const ms = Math.max(0, new Date(toIso).getTime() - new Date(fromIso).getTime());
  if (ms < 1000) return `${ms} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  if (ms < 3_600_000) return `${Math.round(ms / 60_000)} min`;
  return `${Math.round(ms / 3_600_000)} h`;
}

/** Rupees with Indian digit grouping: ₹1,20,000.00. Keeps sub-paisa precision. */
export function rupees(amount: string): string {
  const [whole = "0", fraction = "00"] = amount.split(".");
  return `₹${new Intl.NumberFormat("en-IN").format(BigInt(whole))}.${fraction}`;
}

/** "sms_undeliverable" → "SMS undeliverable". */
export function words(code: string): string {
  const s = code.replace(/[_.]/g, " ").replace(/\b(sms|otp|ttl|smtp|http)\b/gi, (m) => m.toUpperCase());
  return s.charAt(0).toUpperCase() + s.slice(1);
}
