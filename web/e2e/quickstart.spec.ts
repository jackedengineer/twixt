import { randomUUID } from "node:crypto";
import { OPERATOR, callApi, expect, signIn, test } from "./fixtures";

const recentVerifications = /\/verifications\?limit=20$/;

test("a new project is offered a test key, and the steps tick as requests arrive", async ({ page, account, request }) => {
  await page.goto(account.path("test", "quickstart"));
  await expect(page.getByRole("button", { name: "Create a test key" })).toBeVisible();
  await expect(page.getByText("Waiting for your first request")).toBeVisible();
  await expect(page.getByText("Before you run it, put your key in place of sk_test_...")).toBeVisible();

  const key = await account.createKey("test");
  const created = await callApi(request, key, "/v1/verifications", { to: { phone_number: "+919876543210" } });
  expect(created.status()).toBe(201);
  const ver = await created.json();

  await expect(page.getByRole("heading", { name: "Send a code (done)" })).toBeVisible();
  await expect(page.getByText(`/v1/verifications/${ver.id}/check`)).toBeVisible();

  await callApi(request, key, `/v1/verifications/${ver.id}/check`, { code: "123456" });
  await expect(page.getByRole("heading", { name: "Check the code (done)" })).toBeVisible();
});

test("the quickstart does not move when a new project finishes loading", async ({ page, account }) => {
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(recentVerifications, async (route) => {
    await held;
    await route.continue();
  });

  await page.goto(account.path("test", "quickstart"));
  const steps = page.getByRole("list").filter({ has: page.getByRole("heading", { name: "Get a test key" }) });
  await expect(steps).toBeVisible();
  await expect(page.getByRole("button", { name: "Create a test key" })).toHaveCount(0);
  const before = await steps.boundingBox();

  release();
  await expect(page.getByRole("button", { name: "Create a test key" })).toBeVisible();
  await expect(page.getByText("Waiting for your first request")).toBeVisible();
  expect(await steps.boundingBox()).toEqual(before);
});

test("a project that has already sent a code is never offered a key again, even while loading", async ({ page, account, request }) => {
  const key = await account.createKey("test");
  const created = await callApi(request, key, "/v1/verifications", { to: { phone_number: "+919876543210" } });
  expect(created.status()).toBe(201);

  // Hold the answer the steps are decided from, as a slow network would.
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(recentVerifications, async (route) => {
    await held;
    await route.continue();
  });

  await page.goto(account.path("test", "quickstart"));
  await expect(page.getByRole("heading", { name: "Get a test key" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Create a test key" })).toHaveCount(0);
  await expect(page.getByText("Waiting for your first request")).toHaveCount(0);

  release();
  // The key cannot be shown again, so the commands hold a stand-in: say so.
  await expect(page.getByText("You already have a working key, but it cannot be shown again")).toBeVisible();
  await expect(page.getByText("Before you run it, put your key in place of sk_test_...")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Send a code (done)" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Create a test key" })).toHaveCount(0);
});

test("the live quickstart offers a live key and an example that sends by email", async ({ page, account }) => {
  await page.goto(account.path("live", "quickstart"));
  await expect(page.getByText("not available yet")).toHaveCount(0);
  await expect(page.getByText('{"to": {"email": "you@example.com"}}')).toBeVisible();
  await expect(page.getByText("phone_number")).toHaveCount(0);

  await expect(page.getByText("Before you run it, put your key in place of sk_live_... and your own address in place of you@example.com.")).toBeVisible();

  await page.getByRole("button", { name: "Create a live key" }).click();
  await expect(page.getByText(/Bearer sk_live_\w{10,}/).first()).toBeVisible();
  // The key is filled in now; the address is still theirs to put in.
  await expect(page.getByText("Before you run it, put your own address in place of you@example.com.")).toBeVisible();

  // A live code costs money, and a new wallet here has none.
  await expect(page.getByText("Your wallet is empty")).toBeVisible();
  await page.getByRole("link", { name: "Open Wallet" }).click();
  await expect(page).toHaveURL(new RegExp(account.path("live", "wallet")));
});

test("the live quickstart waits for a first request once the wallet has money", async ({ page, browser, account }) => {
  const operator = await browser.newPage();
  await signIn(operator, OPERATOR);
  const credited = await operator.request.post(`/dashboard/admin/projects/${account.projectId}/credit`, {
    data: { amount: "10", reference: randomUUID() },
    headers: { Origin: "http://localhost:5173" },
  });
  expect(credited.ok(), await credited.text()).toBe(true);

  await page.goto(account.path("live", "quickstart"));
  await expect(page.getByText("Waiting for your first request")).toBeVisible();
  await expect(page.getByText("Your wallet is empty")).toHaveCount(0);
});
