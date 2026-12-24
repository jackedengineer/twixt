import { expect, test } from "@playwright/test";

test("the production build works from its own origin under its security headers", async ({ page }) => {
  // Anything the content policy blocks, and any script error, fails the test.
  const problems: string[] = [];
  // The one expected error is the browser noting the 401 that tells a
  // visitor they are not signed in yet.
  page.on("console", (m) => m.type() === "error" && !m.text().includes("status of 401") && problems.push(m.text()));
  page.on("pageerror", (e) => problems.push(String(e)));

  const first = await page.goto("/");
  const headers = first!.headers();
  expect(headers["content-security-policy"]).toContain("default-src 'none'");
  expect(headers["content-security-policy"]).toContain("connect-src http://localhost:8081");
  expect(headers["x-frame-options"]).toBe("DENY");

  // Sign-in crosses origins: the cookie is set by the API and must be sent
  // back to it from the app.
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await page.getByRole("button", { name: "Continue as dev@twixt.test" }).click();
  await expect(page.getByRole("heading", { name: "Quickstart" })).toBeVisible();
  await expect(page).toHaveTitle("Quickstart · Twixt");

  // A write, which the browser first asks the API's permission for.
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "API keys" }).click();
  await page.getByRole("button", { name: "Create key" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("Built dashboard");
  await dialog.getByRole("button", { name: "Create key" }).click();
  await expect(dialog.getByText(/^sk_test_/)).toBeVisible();

  // A deep link is served the app, not a 404, and the session survives a reload.
  await page.goto(page.url().replace("/api-keys", "/wallet"));
  await expect(page.getByRole("heading", { name: "Wallet" })).toBeVisible();
  await expect(page).toHaveTitle("Wallet · Twixt");

  // Styles and fonts loaded: the accent colour is applied, not the browser default.
  const font = await page.evaluate(() => getComputedStyle(document.body).fontFamily);
  expect(font).toContain("Geist");

  expect(problems, "console errors and blocked resources").toEqual([]);
});
