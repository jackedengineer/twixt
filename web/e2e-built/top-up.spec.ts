import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { expect, type Page, test } from "@playwright/test";

// Adding money, in the production build under its security headers. The
// API is real and talks to a stand-in for the payment provider; the
// provider's own window is replaced by one with two buttons.
const API = "http://localhost:8081";
const PROVIDER = "http://localhost:8082";

const checkoutScript = `window.Razorpay = class {
  constructor(o) { this.o = o; }
  open() {
    const box = document.createElement("section");
    box.setAttribute("aria-label", "Payment window");
    const add = (name, done) => {
      const b = document.createElement("button");
      b.textContent = name;
      b.onclick = () => { box.remove(); done(); };
      box.append(b);
    };
    box.append(this.o.name + " " + this.o.amount + " " + this.o.order_id);
    add("Pay", () => this.o.handler({}));
    add("Close", () => this.o.modal.ondismiss());
    document.body.append(box);
  }
};`;

test.describe.configure({ mode: "serial" }); // the stand-in's outage is shared
test.beforeEach(({ page }) => page.route("https://checkout.razorpay.com/**", (r) => r.fulfill({ contentType: "text/javascript", body: checkoutScript })));
test.afterEach(({ request }) => request.post(`${PROVIDER}/mode/up`));

/** Opens the live wallet of a new project, which may send live unless it is suspended first. */
async function wallet(page: Page, suspended = false) {
  const res = await page.request.post(`${API}/dashboard/session/dev`, { data: { email: `e2e-${randomUUID()}@twixt.test` }, headers: { Origin: "http://localhost:4173" } });
  const project = (await res.json()).projects[0].id;
  if (suspended) execFileSync("go", ["run", "./cmd/twixt", "admin", "suspend", project], { cwd: "..", env: { ...process.env, TWIXT_ENV: "development" } });
  await page.goto(`/p/${project}/live/wallet`);
  await expect(page.getByText(suspended ? "Suspended" : "On", { exact: true })).toBeVisible();
}

/** Opens the payment window for an amount and returns the order's id. */
async function toPayment(page: Page, amount?: string): Promise<string> {
  await page.getByRole("button", { name: "Add money" }).click();
  const dialog = page.getByRole("dialog");
  if (amount) await dialog.getByLabel("Amount").fill(amount);
  await dialog.getByRole("button", { name: "Continue to payment" }).click();
  const box = page.getByRole("region", { name: "Payment window" });
  await expect(box).toBeVisible();
  await expect(dialog).toBeHidden(); // or it would cover the payment window
  return (await box.textContent())!.match(/order_\d+/)![0];
}

test("money is added once the provider confirms it", async ({ page, request }) => {
  const problems: string[] = [];
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  await wallet(page);

  await page.getByRole("button", { name: "Add money" }).click();
  const dialog = page.getByRole("dialog");
  const go = dialog.getByRole("button", { name: "Continue to payment" });
  await expect(dialog.getByLabel("Amount")).toBeFocused();
  for (const bad of ["99", "10001", "500.001", "abc", ""]) {
    await dialog.getByLabel("Amount").fill(bad);
    await expect(go, bad).toBeDisabled();
  }
  await dialog.getByRole("button", { name: "₹2,000" }).click();
  await expect(dialog.getByLabel("Amount")).toHaveValue("2000");
  await dialog.getByRole("button", { name: "Cancel" }).click();

  const order = await toPayment(page, "1,500.50");
  await request.post(`${PROVIDER}/pay/${order}`);
  await page.getByRole("button", { name: "Pay", exact: true }).click();
  await expect(page.getByRole("status")).toContainText("₹1,500.50 added");
  await expect(page.getByRole("row").filter({ hasText: "Money added" })).toContainText("+₹1,500.50");
  await expect(page.getByText("₹1,500.50", { exact: true }).first()).toBeVisible();
  expect(problems, "console errors and blocked resources").toEqual([]);
});

test("a payment that takes a moment is waited for, and closing the window adds nothing", async ({ page, request }) => {
  await wallet(page);
  await toPayment(page);
  await page.getByRole("button", { name: "Close" }).click();
  await expect(page.getByText("No activity yet")).toBeVisible();
  await expect(page.getByRole("status")).toBeEmpty();

  const order = await toPayment(page, "500");
  await page.getByRole("button", { name: "Pay", exact: true }).click();
  await expect(page.getByRole("status")).toContainText("Confirming your payment");
  await expect(page.getByText("No activity yet")).toBeVisible();
  await request.post(`${PROVIDER}/pay/${order}`);
  await expect(page.getByRole("status")).toContainText("₹500.00 added");
});

test("problems are explained, and a suspended project cannot pay", async ({ page, request }) => {
  await wallet(page);
  await request.post(`${PROVIDER}/mode/down`);
  await page.getByRole("button", { name: "Add money" }).click();
  await page.getByRole("button", { name: "Continue to payment" }).click();
  await expect(page.getByRole("dialog").getByRole("alert")).toContainText("Nothing was charged");

  // A content blocker stops the provider's script.
  await page.route("https://checkout.razorpay.com/**", (r) => r.abort());
  await page.reload();
  await page.getByRole("button", { name: "Add money" }).click();
  await page.getByRole("button", { name: "Continue to payment" }).click();
  await expect(page.getByRole("dialog").getByRole("alert")).toContainText("content blocker");

  await wallet(page, true);
  await expect(page.getByRole("alert")).toContainText("Live sending is suspended");
  await expect(page.getByRole("button", { name: "Add money" })).toHaveCount(0);
});
