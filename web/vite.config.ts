import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, loadEnv, type Plugin, type PluginOption } from "vite";

/**
 * Reads a build setting that must be an https origin, such as
 * https://api.twixt.jacked.dev. Plain http is accepted only for localhost, so a
 * production build can be tested on the machine that made it.
 */
function origin(env: Record<string, string>, name: string): string {
  const raw = env[name] ?? "";
  let url: URL | undefined;
  try {
    url = new URL(raw);
  } catch {
    // Reported below with the other ways it can be wrong.
  }
  const local = url?.protocol === "http:" && url.hostname === "localhost";
  if (!url || (url.protocol !== "https:" && !local) || url.origin !== raw) {
    throw new Error(
      `${name} must be an https origin with no path, such as https://api.example.com (got "${raw}"). ` +
        "A production build without it would ship a dashboard that cannot reach its API.",
    );
  }
  return raw;
}

/**
 * Writes the files a static host needs beside the built app, in the format
 * Cloudflare Pages and Netlify read:
 *
 * - `_headers`: security headers. The content policy allows scripts, styles
 *   and fonts only from the app itself and connections only to the API, so
 *   an injected script has nowhere to load from and nowhere to send to. The
 *   one exception is the payment provider, whose window is a frame opened
 *   by its own script: card details never touch this app.
 * - `_redirects`: every path serves the app, which does its own routing.
 */
function staticHost(api: string): Plugin {
  const policy = [
    "default-src 'none'",
    "script-src 'self' https://checkout.razorpay.com",
    "frame-src https://api.razorpay.com https://checkout.razorpay.com",
    "style-src 'self'",
    "font-src 'self'",
    "img-src 'self' data:",
    `connect-src ${api}`,
    "form-action 'self'",
    "base-uri 'none'",
    "frame-ancestors 'none'",
  ].join("; ");
  const headers = [
    "/*",
    `  Content-Security-Policy: ${policy}`,
    "  Strict-Transport-Security: max-age=63072000; includeSubDomains",
    "  X-Content-Type-Options: nosniff",
    "  X-Frame-Options: DENY",
    "  Referrer-Policy: strict-origin-when-cross-origin",
    "  Permissions-Policy: camera=(), microphone=(), geolocation=(), payment=(self \"https://api.razorpay.com\")",
    "  X-Robots-Tag: noindex",
    "",
    "# File names under /assets contain a hash of their contents.",
    "/assets/*",
    "  Cache-Control: public, max-age=31536000, immutable",
    "",
  ].join("\n");
  return {
    name: "twixt-static-host",
    apply: "build",
    generateBundle() {
      this.emitFile({ type: "asset", fileName: "_headers", source: headers });
      this.emitFile({ type: "asset", fileName: "_redirects", source: "/* /index.html 200\n" });
    },
  };
}

// In development the API is proxied under the same origin as the app, so the
// session cookie is first-party and no CORS is involved. The app's own
// routes never start with /dashboard. A production build is told where the
// API is and refuses to build without knowing.
export default defineConfig(({ command, mode }) => {
  const env = loadEnv(mode, process.cwd(), "VITE_");
  const plugins: PluginOption[] = [react(), tailwindcss()];
  if (command === "build") {
    origin(env, "VITE_PUBLIC_API_URL");
    plugins.push(staticHost(origin(env, "VITE_API_URL")));
  }
  return {
    plugins,
    // Every asset is a file. Vite would otherwise fold small ones into the
    // stylesheet as data: addresses, and the content policy allows fonts
    // only from the app itself, so a small font file would be refused.
    build: { assetsInlineLimit: 0 },
    server: {
      port: 5173,
      strictPort: true,
      proxy: { "/dashboard": { target: process.env.TWIXT_API_URL ?? "http://localhost:8080", changeOrigin: false } },
    },
  };
});
