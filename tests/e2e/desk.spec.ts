import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

import { expect, test } from "./test";

// S07: the front desk of the seeded "Piassa Barbers", open every day. These
// tests use days no other spec books.
test.describe.configure({ mode: "serial" });

const RECEPTIONIST = "tg_100002";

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

test("a walk-in takes a free period in three steps and claims the booking", async ({ browser, page }) => {
  const name = unique("Abebe");
  await signIn(page, `/business/calendar?date=${inDays(9)}`, RECEPTIONIST, "Meron Alemu");
  await expect(page.getByRole("heading", { name: "Calendar" })).toBeVisible();
  const samuel = page.getByRole("region", { name: "Samuel" });
  const free = samuel.getByRole("button", { name: /^Free/ }).first();
  const start = /\d+:\d\d [AP]M/.exec(await free.innerText())?.[0] ?? "no time shown";
  await free.click();

  // S07-AC5: name, service, save.
  const drawer = page.getByRole("dialog", { name: "New booking" });
  await expect(drawer.getByLabel("Name")).toBeFocused();
  await page.keyboard.type(name);
  await drawer.getByLabel("Service").selectOption({ label: "Shave" });
  await expectNoSeriousViolations(page);
  await drawer.getByRole("button", { name: "Save" }).click();

  const panel = page.getByRole("dialog", { name: "Shave" });
  await expect(panel.getByText("Confirmed", { exact: true })).toBeVisible();
  await expect(panel.getByText(new RegExp(`^${start} to `))).toBeVisible();
  await expect(samuel.getByRole("button", { name: new RegExp(name) })).toBeVisible();
  await expectNoSeriousViolations(page);

  await panel.getByRole("button", { name: "Generate claim code" }).click();
  const codeDialog = page.getByRole("dialog", { name: "Claim code" });
  const code = await codeDialog.getByText(/^\d{6}$/).innerText();
  await expectNoSeriousViolations(page);

  const customer = await (await browser.newContext()).newPage();
  await signIn(customer, "/account", `tg_e2e_${name.toLowerCase()}`, "Abebe Kebede");
  await customer.getByRole("button", { name: "Claim a walk-in profile" }).click();
  await customer.getByLabel("Code").fill(code);
  await expectNoSeriousViolations(customer);
  await customer.getByRole("button", { name: "Claim", exact: true }).click();
  await expect(customer.getByRole("dialog")).toHaveCount(0);
  await customer.goto("/bookings");
  await expect(customer.getByText("Shave")).toBeVisible();
  await customer.context().close();

  // The profile now belongs to the customer: no more codes.
  await codeDialog.getByRole("button", { name: "Done" }).click();
  await page.reload();
  await expect(panel.getByText("Confirmed", { exact: true })).toBeVisible();
  await expect(panel.getByRole("button", { name: "Generate claim code" })).toHaveCount(0);
});

test("a booking after hours needs a reason, and the desk can cancel it", async ({ page }) => {
  const name = unique("Tigist");
  await signIn(page, `/business/calendar?date=${inDays(10)}&view=week`, RECEPTIONIST, "Meron Alemu");
  await page.getByRole("button", { name: "New booking" }).click();
  const drawer = page.getByRole("dialog", { name: "New booking" });
  await drawer.getByLabel("Name").fill(name);
  await drawer.getByLabel("Service").selectOption({ label: "Hair colour" });
  await drawer.getByLabel("Time").fill("21:00");
  await drawer.getByRole("button", { name: "Save" }).click();
  await expect(drawer.getByText("That time is outside working hours. Give a reason to book it anyway.")).toBeVisible();
  await drawer.getByLabel("Reason for booking outside working hours").fill("Wedding party");
  await expectNoSeriousViolations(page);
  await drawer.getByRole("button", { name: "Save" }).click();

  const panel = page.getByRole("dialog", { name: "Hair colour" });
  await expect(panel.getByText("Wedding party")).toBeVisible();
  await expect(page.getByRole("button", { name: new RegExp(`${name}.*After hours`) })).toBeVisible();
  await panel.getByRole("button", { name: "Cancel booking" }).click();
  const dialog = page.getByRole("dialog", { name: "Cancel booking" });
  await dialog.getByLabel("Reason shown to the customer").fill("The room is closed");
  await dialog.getByRole("button", { name: "Cancel booking" }).click();
  await expect(panel.getByText("Cancelled", { exact: true }).first()).toBeVisible();
  await expect(page.getByRole("button", { name: new RegExp(name) })).toHaveCount(0);
});
