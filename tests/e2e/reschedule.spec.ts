import { execFileSync } from "node:child_process";

import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

import { expect, test } from "./test";

// S09: rescheduling at the seeded "Juniper Hair Studio" and "Foxglove Barbers".
// Each run books a time of its own, so a rerun meets a changed calendar only.
test.describe.configure({ mode: "serial" });

async function expectNoSeriousViolations(page: Page) {
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  const serious = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

async function signIn(page: Page, returnTo: string, subject: string, name: string) {
  await page.goto(`/sign-in?return_to=${encodeURIComponent(returnTo)}`);
  await page.getByRole("link", { name: "Continue with Telegram" }).click();
  await page.getByLabel("Subject").fill(subject);
  await page.getByLabel("Name").fill(name);
  await page.getByRole("button", { name: "Continue" }).click();
}

const inDays = (n: number) => new Date(Date.now() + n * 86_400_000).toISOString().slice(0, 10);
const unique = (name: string) => `${name}${Date.now().toString(36)}`;
const slots = (page: Page) => page.getByRole("button", { name: /^\d+:\d\d [AP]M E[SD]T$/ });

/** Only the hash of a manage link is stored; the seed command issues a readable one. */
function manageLink(bookingId: string): string {
  // Playwright runs in web/.
  return execFileSync("go", ["run", "./cmd/seed", "manage-link", bookingId], { cwd: "..", encoding: "utf8" }).trim();
}

/** Books at the desk, far enough ahead to be free to change, and returns the booking's ID. */
async function bookAtDesk(page: Page, name: string, day: number): Promise<string> {
  await signIn(page, `/business/calendar?date=${inDays(day)}`, "tg_100002", "Priya Shah");
  await page.getByRole("region", { name: "Samuel" }).getByRole("button", { name: /^Free/ }).first().click();
  const drawer = page.getByRole("dialog", { name: "New booking" });
  await drawer.getByLabel("Name").fill(name);
  await drawer.getByLabel("Service").selectOption({ label: "Shave" });
  await drawer.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("dialog", { name: "Shave" }).getByText("Confirmed", { exact: true })).toBeVisible();
  return new URL(page.url()).searchParams.get("booking") ?? "";
}

test("a guest moves a booking with a manage link, then cancels it with the new one", async ({ browser, page }) => {
  const name = unique("Hirut");
  const old = manageLink(await bookAtDesk(page, name, 6));

  const guest = await (await browser.newContext()).newPage();
  await guest.goto(old);
  await expect(guest.getByText(name)).toBeVisible();
  await expectNoSeriousViolations(guest);
  await guest.getByRole("link", { name: "Reschedule" }).click();
  await expect(slots(guest).first()).toBeVisible();
  await expectNoSeriousViolations(guest);
  const chosen = slots(guest).last();
  const time = (await chosen.innerText()).replace(/ E[SD]T/, "");
  await chosen.click();
  await guest.getByRole("button", { name: "Confirm new time" }).click();
  await expect(guest.getByText("Rescheduled. Use the new link from now on.")).toBeVisible();
  await expect(guest.getByText(new RegExp(`^${time} to `))).toBeVisible();
  await expectNoSeriousViolations(guest);
  const next = new URL(await guest.getByLabel("New link").inputValue()).pathname;
  expect(next).not.toBe(old);

  await guest.goto(old);
  await expect(guest.getByRole("heading", { name: "This link has expired or was already used." })).toBeVisible();
  await expectNoSeriousViolations(guest);

  await guest.goto(next);
  await guest.getByRole("button", { name: "Cancel booking" }).click();
  const dialog = guest.getByRole("dialog", { name: "Cancel booking" });
  await expect(dialog.getByText("There is no penalty.", { exact: false })).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel booking" }).click();
  await expect(guest.getByText("Cancelled", { exact: true })).toBeVisible();
  await guest.context().close();
});

test("the front desk moves a booking to another staff member with a reason", async ({ page }) => {
  const name = unique("Abel");
  await bookAtDesk(page, name, 7);
  await page.getByRole("dialog", { name: "Shave" }).getByRole("button", { name: "Reschedule" }).click();
  const drawer = page.getByRole("dialog", { name: "Reschedule" });
  await drawer.getByLabel("Staff").selectOption({ label: "Leah" });
  await drawer.getByLabel("Reason shown to the customer").fill("Samuel is away");
  await expectNoSeriousViolations(page);
  await drawer.getByRole("button", { name: "Move booking" }).click();
  await expect(drawer).toHaveCount(0);
  const panel = page.getByRole("dialog", { name: "Shave" });
  await expect(panel.getByText("Rescheduled", { exact: true })).toBeVisible();
  await expect(panel.getByText("Samuel is away")).toBeVisible();
  await expect(page.getByRole("region", { name: "Leah" }).getByRole("button", { name: new RegExp(name) })).toBeVisible();

  // Frees Leah's time for the next run.
  await panel.getByRole("button", { name: "Cancel booking" }).click();
  const cancel = page.getByRole("dialog", { name: "Cancel booking" });
  await cancel.getByLabel("Reason shown to the customer").fill("Closed after all");
  await cancel.getByRole("button", { name: "Cancel booking" }).click();
  await expect(panel.getByText("Closed after all").first()).toBeVisible();
});

test("a signed-in customer reschedules from the booking page", async ({ page }) => {
  const name = unique("Selam");
  await page.goto("/p/juniper-hair-studio");
  await page.getByRole("link", { name: "Book Haircut" }).click();
  // The haircut has options, so the flow opens on the services.
  const next = page.getByRole("button", { name: "Continue" });
  await next.click();
  await expect(slots(page).first()).toBeVisible();
  // Beyond the free cancellation time, whatever hour the test runs at.
  await page.getByRole("group", { name: "Day" }).getByRole("button", { name: /free/ }).nth(3).click();
  await slots(page).first().click();
  await next.click();
  await page.getByRole("link", { name: "Continue with Telegram" }).click();
  await page.getByLabel("Subject").fill(`tg_e2e_${name.toLowerCase()}`);
  await page.getByLabel("Name").fill(name);
  await page.getByRole("button", { name: "Continue" }).click();
  await page.getByRole("button", { name: "Confirm booking" }).click();
  await page.getByRole("link", { name: "View booking" }).click();

  await page.getByRole("link", { name: "Reschedule" }).click();
  await expect(page.getByRole("heading", { name: "Choose a new time" })).toBeVisible();
  const chosen = slots(page).last();
  const time = (await chosen.innerText()).replace(/ E[SD]T/, "");
  await chosen.click();
  await expectNoSeriousViolations(page);
  await page.getByRole("button", { name: "Confirm new time" }).click();
  await expect(page.getByText(new RegExp(`^${time} to `))).toBeVisible();
  await expect(page.getByText("You can reschedule once.")).toBeVisible();
  await expect(page.locator("strong", { hasText: "Rescheduled" })).toBeVisible();

  // Frees the time for the next run.
  await page.getByRole("button", { name: "Cancel booking" }).click();
  await page.getByRole("dialog", { name: "Cancel booking" }).getByRole("button", { name: "Cancel booking" }).click();
  await expect(page.locator("[data-slot='badge']", { hasText: "Cancelled" })).toBeVisible();
});
