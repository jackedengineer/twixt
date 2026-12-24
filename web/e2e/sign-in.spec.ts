import { expect, signIn, test } from "./fixtures";

test("a visitor is asked to sign in, and can sign out again", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();

  await page.getByRole("button", { name: "Continue as dev@twixt.test" }).click();
  await expect(page.getByRole("heading", { name: "Quickstart" })).toBeVisible();
  await expect(page.getByRole("status")).toContainText("Test mode");

  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
});

test("the mode switch moves between test and live", async ({ page, account }) => {
  await page.goto(account.path("test", "api-keys"));
  await expect(page.getByRole("status")).toContainText("Test mode");

  await page.getByRole("group", { name: "Mode" }).getByRole("button", { name: "live" }).click();
  await expect(page).toHaveURL(new RegExp(`/p/${account.projectId}/live/`));
  await expect(page.getByRole("status")).toHaveCount(0);
});

test("one user cannot open another user's project", async ({ page, account, browser }) => {
  await account.createKey("test", "Only mine");
  await page.goto(account.path("test", "api-keys"));
  await expect(page.getByRole("cell", { name: "Only mine" })).toBeVisible();

  const other = await browser.newContext();
  const stranger = await other.newPage();
  const theirs = await signIn(stranger);
  await stranger.goto(account.path("test", "api-keys"));
  // They land in their own project instead.
  await expect(stranger).toHaveURL(new RegExp(`/p/${theirs.projectId}/`));
  await expect(stranger.getByText("Only mine")).toHaveCount(0);
  const direct = await stranger.request.get(`/dashboard/projects/${account.projectId}/test/api_keys`);
  expect(direct.status()).toBe(404);
  await other.close();
});
