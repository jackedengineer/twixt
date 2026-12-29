import { defineConfig, devices } from "@playwright/test";

// Tests the dashboard as it is deployed, which the main suite does not: a
// production build, served as static files under its security headers, on
// a different origin from the API. Sign-in then depends on CORS, on the
// session cookie crossing origins, and on the content policy allowing
// exactly what the app needs. Those are the things that work in
// development, where one origin serves everything, and break on the first
// deploy.
//
// It runs its own API on :8081 so it never disturbs one already running.
const api = "http://localhost:8081";
const app = "http://localhost:4173";
const provider = "http://localhost:8082";

export default defineConfig({
  testDir: "e2e-built",
  forbidOnly: Boolean(process.env.CI),
  reporter: process.env.CI ? [["github"], ["list"]] : "list",
  use: { baseURL: app, trace: "retain-on-failure" },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
  webServer: [
    { command: "node scripts/fake-razorpay.mjs 8082", url: `${provider}/health`, reuseExistingServer: false },
    {
      command: "cd .. && go run ./cmd/twixt migrate && go run ./cmd/twixt api",
      url: `${api}/healthz`,
      reuseExistingServer: false,
      timeout: 180_000,
      env: {
        TWIXT_ENV: "development", TWIXT_HTTP_ADDR: ":8081", TWIXT_PUBLIC_URL: api, TWIXT_DASHBOARD_ORIGIN: app,
        // Payments go to the stand-in below. None of these is a real credential.
        TWIXT_RAZORPAY_KEY_ID: "rzp_test_e2e", TWIXT_RAZORPAY_KEY_SECRET: "e2e", TWIXT_RAZORPAY_WEBHOOK_SECRET: "e2e", TWIXT_RAZORPAY_API_URL: provider,
      },
    },
    {
      command: "pnpm build && node scripts/serve-dist.mjs 4173",
      url: app,
      reuseExistingServer: false,
      timeout: 120_000,
      env: { VITE_API_URL: api, VITE_PUBLIC_API_URL: api },
    },
  ],
});
