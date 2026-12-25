import { callApi, expect, test } from "./fixtures";

const recentVerifications = /\/verifications\?limit=20$/;

test("a new project is offered a test key, and the steps tick as requests arrive", async ({ page, account, request }) => {
  await page.goto(account.path("test", "quickstart"));
  await expect(page.getByRole("button", { name: "Create a test key" })).toBeVisible();
  await expect(page.getByText("Waiting for your first request")).toBeVisible();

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
  await expect(page.getByText("You already have a working key")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Send a code (done)" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Create a test key" })).toHaveCount(0);
});
