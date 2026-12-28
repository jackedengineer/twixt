import { callApi, expect, test } from "./fixtures";

// A phone-sized screen. Someone following a link from their phone must be
// able to get around and read every screen.
test.use({ viewport: { width: 375, height: 812 } });

const screens = ["quickstart", "messages", "api-keys", "domains", "suppressions", "webhooks", "wallet"];

test("on a narrow screen the menu is a drawer and no screen scrolls sideways", async ({ page, account, request }) => {
  // Something in the tables, so they are as wide as they get.
  const key = await account.createKey("test", "A key with a fairly long name");
  const made = await callApi(request, key, "/v1/verifications", { to: { phone_number: "+919876543210" } });
  const verification = (await made.json()).id;
  await callApi(request, key, "/v1/webhook_endpoints", { url: "https://example.com/hooks/twixt/a-long-path" });

  await page.goto(account.path("test", "quickstart"));
  const nav = page.getByRole("navigation", { name: "Main" });
  const menu = page.getByRole("button", { name: "Menu", exact: true });
  await expect(nav).toBeHidden();
  await expect(menu).toHaveAttribute("aria-expanded", "false");

  // Opening moves focus into the drawer; Escape closes it and gives focus back.
  await menu.click();
  await expect(nav).toBeVisible();
  await expect(nav.getByRole("link", { name: "Quickstart" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(nav).toBeHidden();
  await expect(menu).toBeFocused();

  // A dialog opened from the drawer is on screen, above it.
  await menu.click();
  await page.getByRole("button", { name: "Rename project" }).click();
  await expect(page.getByRole("dialog").getByRole("button", { name: "Save name" })).toBeInViewport({ ratio: 1 });
  await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
  await page.keyboard.press("Escape");

  // Choosing a destination closes it.
  await menu.click();
  await nav.getByRole("link", { name: "Wallet" }).click();
  await expect(page.getByRole("heading", { name: "Wallet" })).toBeVisible();
  await expect(nav).toBeHidden();

  for (const path of [...screens.map((s) => account.path("test", s)), account.path("test", `messages/verifications/${verification}`)]) {
    await page.goto(path);
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    const sideways = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(sideways, `${path} is wider than the screen`).toBeLessThanOrEqual(0);
  }
});

test("on a wide screen the menu is always there", async ({ page, account }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto(account.path("test", "quickstart"));
  await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Menu", exact: true })).toBeHidden();
});
