// Checks every text/background pair in src/styles.css against WCAG AA.
// Run: node scripts/contrast.mjs
import { readFileSync } from "node:fs";

const css = readFileSync(new URL("../src/styles.css", import.meta.url), "utf8");
const block = (re) => Object.fromEntries([...css.match(re)[1].matchAll(/--([\w-]+):\s*(#[0-9a-f]{6})/gi)].map((m) => [m[1], m[2]]));
const themes = { light: block(/:root\s*{([^}]*)}/), dark: block(/prefers-color-scheme: dark\)\s*{\s*:root\s*{([^}]*)}/) };

const lum = (hex) => {
  const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const ratio = (a, b) => (Math.max(lum(a), lum(b)) + 0.05) / (Math.min(lum(a), lum(b)) + 0.05);

const pairs = [];
for (const fg of ["text", "muted", "accent", "ok", "fail", "pending"]) for (const bg of ["bg", "surface", "sunken"]) pairs.push([fg, bg]);
pairs.push(["on-accent", "accent"], ["on-accent", "accent-hover"], ["strip-text", "strip-bg"]);

let failed = 0;
for (const [name, t] of Object.entries(themes)) {
  for (const [fg, bg] of pairs) {
    const r = ratio(t[fg], t[bg]);
    if (r < 4.5) {
      failed++;
      console.log(`FAIL ${name}: ${fg} on ${bg} = ${r.toFixed(2)}`);
    }
  }
}
console.log(failed ? `${failed} pairs below 4.5:1` : `all ${pairs.length * 2} pairs meet 4.5:1`);
process.exit(failed ? 1 : 0);
