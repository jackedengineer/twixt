import { expect, test } from "./fixtures";

test("a domain is added, checked and deleted", async ({ page, account }) => {
  await page.goto(account.path("test", "domains"));
  await expect(page.getByText("No domains yet")).toBeVisible();

  await page.getByRole("button", { name: "Add domain" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Domain").fill("https://acme.example/path");
  await dialog.getByRole("button", { name: "Add domain" }).click();
  await expect(dialog.getByRole("alert")).toContainText("not a valid domain");

  await dialog.getByLabel("Domain").fill("mail.acme.example");
  await dialog.getByRole("button", { name: "Add domain" }).click();
  await expect(page.getByText("Pending")).toBeVisible();
  await expect(page.getByRole("button", { name: "Copy value" })).toHaveCount(3);

  await page.getByRole("button", { name: "Check now" }).click();
  await expect(page.getByText("Verified", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Check now" })).toHaveCount(0);

  await page.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Delete domain" }).click();
  await expect(page.getByText("No domains yet")).toBeVisible();
});

test("a domain that fails can be started again", async ({ page, account }) => {
  await page.goto(account.path("test", "domains"));
  await page.getByRole("button", { name: "Add domain" }).click();
  await page.getByRole("dialog").getByLabel("Domain").fill("fails.twixt.test");
  await page.getByRole("dialog").getByRole("button", { name: "Add domain" }).click();
  await page.getByRole("button", { name: "Check now" }).click();
  await expect(page.getByText("Failed", { exact: true })).toBeVisible();

  await page.getByRole("button", { name: "Start again" }).click();
  await expect(page.getByText("Pending")).toBeVisible();
});

test("an address is suppressed, found and released", async ({ page, account }) => {
  await page.goto(account.path("test", "suppressions"));
  await expect(page.getByText("No suppressed addresses")).toBeVisible();

  await page.getByRole("button", { name: "Add address" }).click();
  await page.getByRole("dialog").getByLabel("Email address").fill("Opted.Out@example.com");
  await page.getByRole("dialog").getByRole("button", { name: "Suppress address" }).click();
  const row = page.getByRole("row").filter({ hasText: "opted.out@example.com" });
  await expect(row).toContainText("Added by hand");

  const find = page.getByRole("searchbox", { name: "Find an address" });
  await find.fill("someone.else@example.com");
  await find.press("Enter");
  await expect(page.getByText("Not suppressed")).toBeVisible();
  await find.fill("");
  await expect(row).toBeVisible();

  await row.getByRole("button", { name: "Remove" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Remove" }).click();
  await expect(page.getByText("No suppressed addresses")).toBeVisible();
});

test("a webhook endpoint shows its secret once and can be deleted", async ({ page, account }) => {
  await page.goto(account.path("test", "webhooks"));
  await page.getByRole("button", { name: "Add endpoint" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Endpoint URL").fill("https://example.com/webhooks/twixt");
  await dialog.getByRole("button", { name: "Add endpoint" }).click();
  await expect(dialog.getByRole("heading", { name: "Copy your signing secret now" })).toBeVisible();
  const secret = (await dialog.getByText(/^whsec_/).textContent()) ?? "";
  expect(secret.length).toBeGreaterThan(20);
  await dialog.getByRole("button", { name: "Done" }).click();

  const row = page.getByRole("row").filter({ hasText: "https://example.com/webhooks/twixt" });
  await expect(row).toBeVisible();
  await expect(page.getByText(secret)).toHaveCount(0);

  await row.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("dialog").getByRole("button", { name: /^Delete/ }).click();
  await expect(row).toHaveCount(0);
});

test("a new project's wallet is empty, and it may send live within a small daily limit", async ({ page, account }) => {
  await page.goto(account.path("live", "wallet"));
  await expect(page.getByText("Live sending").locator("..")).toContainText("On");
  await expect(page.getByText("₹0.00 of ₹5.00")).toBeVisible();
  await expect(page.getByText("No activity yet")).toBeVisible();
});

test("a project is renamed, with the subject line it produces shown first", async ({ page, account }) => {
  await page.goto(account.path("test", "messages"));
  const project = page.getByLabel("Project", { exact: true });
  await expect(project.locator("option:checked")).toHaveText("My first project");

  await page.getByRole("button", { name: "Rename project" }).click();
  const dialog = page.getByRole("dialog");
  // The name nobody chose is not offered as a starting point.
  await expect(dialog.getByLabel("Name")).toHaveValue("");
  await expect(dialog.getByRole("button", { name: "Save name" })).toBeDisabled();

  await dialog.getByLabel("Name").fill("acme.example");
  await dialog.getByRole("button", { name: "Save name" }).click();
  await expect(dialog.getByRole("alert")).toContainText("cannot be used");
  await expect(dialog.getByText("Subject line")).toBeHidden();

  await dialog.getByLabel("Name").fill("Acme Stores");
  await expect(dialog.getByText("482917 is your Acme Stores verification code")).toBeVisible();
  await dialog.getByRole("button", { name: "Save name" }).click();
  await expect(dialog).toBeHidden();
  await expect(project.locator("option:checked")).toHaveText("Acme Stores");
  await expect(page).toHaveURL(/\/test\/messages$/);
});
