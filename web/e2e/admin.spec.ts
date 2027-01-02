import type { Browser } from "@playwright/test";
import { OPERATOR, expect, signIn, test } from "./fixtures";

/** The admin screen in a browser of its own, narrowed to one person's project. */
async function adminFor(browser: Browser, email: string) {
  const page = await (await browser.newContext()).newPage();
  const operator = await signIn(page, OPERATOR);
  await page.goto(operator.path("test", "quickstart"));
  await page.getByRole("link", { name: "Admin" }).click();
  await page.getByRole("searchbox", { name: "Find a project" }).fill(email);
  const row = page.getByRole("row").filter({ hasText: email });
  await expect(page.getByRole("row")).toHaveCount(2); // the heading, and theirs
  return { page, row };
}

test("an operator adds credit and the person sees it in their wallet", async ({ page, account, browser }) => {
  const admin = await adminFor(browser, account.email);
  await expect(admin.row).toContainText("₹0.00");
  await admin.row.getByRole("button", { name: "Add credit" }).click();
  const dialog = admin.page.getByRole("dialog");
  await expect(dialog).toContainText(account.email);

  await dialog.getByLabel("Amount in rupees").fill("5000");
  await expect(dialog.getByRole("button", { name: "Add credit" })).toBeDisabled();
  await dialog.getByRole("button", { name: "₹100", exact: true }).click();
  await dialog.getByRole("button", { name: "Add ₹100.00" }).dblclick(); // one opening, one credit
  await expect(admin.page.getByRole("status")).toContainText(`₹100.00 added for ${account.email}`);
  await expect(admin.row).toContainText("₹100.00");

  await admin.row.getByRole("button", { name: "Add credit" }).click();
  await dialog.getByLabel("Amount in rupees").fill("7.5");
  await dialog.getByRole("button", { name: "Add ₹7.50" }).click();
  await expect(admin.row).toContainText("₹107.50");

  await page.goto(account.path("live", "wallet"));
  await expect(page.getByRole("row").filter({ hasText: "Credit from Twixt" })).toHaveCount(2);
  // The balance is in the side menu too; this is the Wallet screen's own.
  await expect(page.getByRole("main").getByText("₹107.50")).toBeVisible();
});

test("an operator sets a limit, and suspends and resumes a project", async ({ page, account, browser }) => {
  const admin = await adminFor(browser, account.email);
  const dialog = admin.page.getByRole("dialog");
  await admin.row.getByRole("button", { name: "Manage" }).click();
  await dialog.getByLabel("Daily limit in rupees").fill("250");
  await dialog.getByRole("button", { name: "Save limit" }).click();
  await expect(admin.row).toContainText("₹250.00");

  await admin.row.getByRole("button", { name: "Manage" }).click();
  await dialog.getByRole("button", { name: "Suspend live sending" }).click();
  await expect(admin.row).toContainText("Suspended");
  await page.goto(account.path("live", "wallet"));
  await expect(page.getByRole("alert")).toContainText("Live sending is suspended");

  await admin.row.getByRole("button", { name: "Manage" }).click();
  await dialog.getByRole("button", { name: "Resume live sending" }).click();
  await expect(admin.row).toContainText("Live");
  await page.reload();
  await expect(page.getByText("₹250.00")).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);
});

test("nobody else can open the admin screen", async ({ page, account }) => {
  await page.goto("/admin");
  await expect(page).toHaveURL(new RegExp(account.path("test", "quickstart")));
  await expect(page.getByRole("link", { name: "Admin" })).toHaveCount(0);
});

test("credit can be added from a phone without scrolling sideways", async ({ account, browser }) => {
  const admin = await adminFor(browser, account.email);
  await admin.page.setViewportSize({ width: 375, height: 740 });
  const add = admin.row.getByRole("button", { name: "Add credit" });
  await expect(add).toBeInViewport({ ratio: 1 });
  await add.click();
  await admin.page.getByRole("dialog").getByRole("button", { name: "Add ₹50.00" }).click();
  await expect(admin.row).toContainText("₹50.00");
  expect(await admin.page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
});
