import { defineConfig, devices } from "@playwright/test";

// The tests drive the real dashboard against the real API and Postgres:
// nothing is mocked. Each test signs in as a new user, which creates a new
// organization and project, so tests never see each other's data and can
// run against a database that is already in use.
//
// Locally they use the API and dev server you already have running, and
// start them if you do not. The API listens on :8080 and needs Postgres
// (`make up`) and DATABASE_URL.
const ci = Boolean(process.env.CI);

export default defineConfig({
  testDir: "e2e",
  fullyParallel: true,
  forbidOnly: ci,
  retries: ci ? 1 : 0,
  reporter: ci ? [["github"], ["list"]] : "list",
  use: {
    baseURL: "http://localhost:5173",
    trace: "retain-on-failure",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
  webServer: [
    {
      command: "cd .. && go run ./cmd/twixt migrate && go run ./cmd/twixt api",
      url: "http://localhost:8080/healthz",
      reuseExistingServer: !ci,
      timeout: 180_000,
      env: { TWIXT_ENV: "development", TWIXT_OPERATORS: "operator@twixt.test" },
    },
    { command: "pnpm dev", url: "http://localhost:5173", reuseExistingServer: !ci },
  ],
});
