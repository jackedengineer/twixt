import { API_URL, callApi, expect, test } from "./fixtures";

test("a key made in the dashboard sends a verification that the dashboard then explains", async ({ page, account, request }) => {
  await page.goto(account.path("test", "api-keys"));
  await expect(page.getByText("No test keys yet")).toBeVisible();

  await page.getByRole("button", { name: "Create key" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("Checkout server");
  await dialog.getByRole("button", { name: "Create key" }).click();
  await expect(dialog.getByRole("heading", { name: "Copy your key now" })).toBeVisible();
  const key = (await dialog.getByText(/^sk_test_/).textContent()) ?? "";
  await dialog.getByRole("button", { name: "Done" }).click();

  // The key is shown once: afterwards only its name and last characters.
  await expect(page.getByRole("cell", { name: "Checkout server" })).toBeVisible();
  await expect(page.getByText(key)).toHaveCount(0);

  const created = await callApi(request, key, "/v1/verifications", { to: { phone_number: "+919876543210" } });
  expect(created.status()).toBe(201);
  const ver = await created.json();

  await page.goto(account.path("test", "messages"));
  await page.getByRole("link", { name: ver.id }).click();
  await expect(page.getByText("Accepted")).toBeVisible();
  await expect(page.getByText("None yet")).toBeVisible();

  const checked = await callApi(request, key, `/v1/verifications/${ver.id}/check`, { code: "123456" });
  expect((await checked.json()).valid).toBe(true);
  await page.reload();
  await expect(page.getByText("Verified").first()).toBeVisible();
  await expect(page.getByText("None yet")).toHaveCount(0);
});

test("a bounced test email shows as bounced, with its body", async ({ page, account, request }) => {
  const key = await account.createKey("test");
  const sent = await callApi(request, key, "/v1/emails", {
    from: "Acme <hello@acme.example>",
    to: "undeliverable@twixt.test",
    subject: "Your receipt from Acme",
    text: "Thanks for your order.",
  });
  expect(sent.status()).toBe(201);
  const mail = await sent.json();

  await page.goto(account.path("test", "messages"));
  await page.getByRole("group", { name: "Kind of message" }).getByRole("button", { name: "Emails" }).click();
  const row = page.getByRole("row").filter({ hasText: "Your receipt from Acme" });
  await expect(row).toContainText("Bounced");
  await row.getByRole("link", { name: mail.id }).click();

  await expect(page.getByRole("heading", { name: "Your receipt from Acme" })).toBeVisible();
  await expect(page.getByText("Thanks for your order.")).toBeVisible();
  await expect(page.getByText("0 of 1")).toBeVisible();
});

test("a revoked key stops working", async ({ page, account, request }) => {
  const key = await account.createKey("test", "Old laptop");
  await page.goto(account.path("test", "api-keys"));
  await page.getByRole("row").filter({ hasText: "Old laptop" }).getByRole("button", { name: "Revoke" }).click();
  await page.getByRole("dialog").getByRole("button", { name: /^Revoke/ }).click();
  await expect(page.getByRole("row").filter({ hasText: "Old laptop" })).toContainText("Revoked");

  const res = await request.get(`${API_URL}/v1/whoami`, { headers: { Authorization: `Bearer ${key}` } });
  expect(res.status()).toBe(401);
});
