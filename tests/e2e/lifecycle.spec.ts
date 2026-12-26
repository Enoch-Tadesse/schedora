import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

import { expect, test } from "./test";

// S08: requests and cancellations against the seeded "Foxglove Barbers", which
// answers each request by hand (go run ./cmd/seed). Shave is free to cancel
// until it starts; hair colour needs three days' notice. The tests share one
// calendar and one request list, so they run one after another.
test.describe.configure({ mode: "serial" });

const PROVIDER = "/p/foxglove-barbers";
const RECEPTIONIST = "tg_100002";

async function expectNoSeriousViolations(page: Page) {
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  const serious = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

async function signIn(page: Page, subject: string, name: string) {
  await page.getByRole("link", { name: "Continue with Telegram" }).click();
  await expect(page.getByRole("heading", { name: "Sign in with Telegram" })).toBeVisible();
  await page.getByLabel("Subject").fill(subject);
  await page.getByLabel("Name").fill(name);
  await page.getByRole("button", { name: "Continue" }).click();
}

/** Sends a request as a fresh customer and opens the booking. */
async function request(page: Page, service: string, nth: number, name: string) {
  await page.goto(PROVIDER);
  await page.getByRole("link", { name: `Book ${service}` }).click();
  // Neither service has options, so the flow opens on the times.
  await expect(page.getByRole("heading", { name: "Choose a time" })).toBeVisible();
  await page.getByRole("button", { name: /^\d+:\d\d [AP]M E[SD]T$/ }).nth(nth).click();
  await page.getByRole("button", { name: "Continue" }).click();
  await page.waitForURL(/\/sign-in/);
  await signIn(page, `tg_e2e_${name.toLowerCase()}`, name);
  await page.getByRole("button", { name: "Confirm booking" }).click();
  await page.waitForURL("**/bookings/bkg_*/created");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Request sent");
  await page.getByRole("link", { name: "View booking" }).click();
  await expect(page.getByText("Requested", { exact: true })).toBeVisible();
}

async function openRequests(page: Page) {
  await page.goto(`/sign-in?return_to=${encodeURIComponent("/business/requests")}`);
  await signIn(page, RECEPTIONIST, "Priya Shah");
  await expect(page.getByRole("heading", { name: "Requests" })).toBeVisible();
}

/** Unique per run, so a rerun never meets the last run's customers. */
const unique = (name: string) => `${name}${Date.now().toString(36)}`;

test("a request is approved, then cancelled on time", async ({ browser, page }) => {
  const name = unique("Hirut");
  await request(page, "Shave", 0, name);
  await expect(page.getByText("Requests can't be rescheduled. Cancel and book again.")).toBeVisible();
  await expectNoSeriousViolations(page);

  const desk = await (await browser.newContext()).newPage();
  await openRequests(desk);
  await expect(desk.getByText(name)).toBeVisible();
  await expectNoSeriousViolations(desk);
  await desk.getByRole("button", { name: `Approve ${name}, Shave` }).click();
  await expect(desk.getByText("Approved", { exact: true })).toBeVisible();
  await expect(desk.getByRole("button", { name: `Approve ${name}, Shave` })).toHaveCount(0);
  await desk.context().close();

  await page.reload();
  await expect(page.getByText("Confirmed", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Cancel booking" }).click();
  const dialog = page.getByRole("dialog", { name: "Cancel booking" });
  await expect(dialog.getByText("You are cancelling on time. There is no penalty.")).toBeVisible();
  await expect(dialog.getByRole("checkbox")).toHaveCount(0);
  await expectNoSeriousViolations(page);
  await dialog.getByRole("button", { name: "Cancel booking" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.locator("[data-slot='badge']", { hasText: "Cancelled" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Book again" })).toBeVisible();
});

test("a late cancellation names the strike and needs an acknowledgement", async ({ browser, page }) => {
  const name = unique("Kalkidan");
  await request(page, "Hair color", 2, name);
  const desk = await (await browser.newContext()).newPage();
  await openRequests(desk);
  await desk.getByRole("button", { name: `Approve ${name}, Hair color` }).click();
  await expect(desk.getByText("Approved", { exact: true })).toBeVisible();
  await desk.context().close();

  await page.reload();
  await page.getByRole("button", { name: "Cancel booking" }).click();
  const dialog = page.getByRole("dialog", { name: "Cancel booking" });
  await expect(dialog.getByText("A strike is added to your account.")).toBeVisible();
  await expectNoSeriousViolations(page);
  await dialog.getByRole("button", { name: "Cancel booking" }).click();
  await expect(dialog.getByText("Confirm that you understand to cancel.")).toBeVisible();
  await dialog.getByRole("checkbox", { name: "I understand and want to cancel" }).check();
  await dialog.getByRole("button", { name: "Cancel booking" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.locator("[data-slot='badge']", { hasText: "Cancelled" })).toBeVisible();
});

test("the business declines a request with a reason the customer reads", async ({ browser, page }) => {
  const name = unique("Yonas");
  await request(page, "Shave", 6, name);
  const desk = await (await browser.newContext()).newPage();
  await openRequests(desk);
  await desk.getByRole("button", { name: `Decline ${name}, Shave` }).click();
  const dialog = desk.getByRole("dialog", { name: "Decline request" });
  await dialog.getByLabel("Reason shown to the customer").fill("Closed for a family event");
  await expectNoSeriousViolations(desk);
  await dialog.getByRole("button", { name: "Decline" }).click();
  await expect(desk.getByText("Request declined")).toBeVisible();
  await desk.context().close();

  await page.reload();
  await expect(page.locator("[data-slot='badge']", { hasText: "Declined" })).toBeVisible();
  await expect(page.getByText("Closed for a family event").first()).toBeVisible();
  await expect(page.getByRole("link", { name: "Book again" })).toHaveAttribute("href", PROVIDER);
});
