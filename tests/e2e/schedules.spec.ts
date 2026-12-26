import type { Browser, Page } from "@playwright/test";

import { expectNoSeriousViolations, openBusiness, seed, setHours, signIn } from "./steps";
import { expect, test } from "./test";

// S13: an owner puts a staff member on leave and settles the bookings under
// it. The business is new, so no other spec shares its calendar.

/** The date in New York, some days from now. */
const inDays = (n: number) => new Intl.DateTimeFormat("en-CA", { timeZone: "America/New_York" }).format(Date.now() + n * 86_400_000);

/** A walk-in with Hannah that its customer then claims. */
async function customerWithBooking(browser: Browser, owner: Page, name: string, date: string, time: string): Promise<Page> {
  await owner.goto(`/business/calendar?date=${date}`);
  await owner.getByRole("button", { name: "New booking", exact: true }).click();
  const drawer = owner.getByRole("dialog", { name: "New booking" });
  await drawer.getByLabel("Name").fill(name);
  await drawer.getByLabel("Service").selectOption({ label: "Haircut" });
  await drawer.getByLabel("Staff").selectOption({ label: "Hannah" });
  await drawer.getByLabel("Time").fill(time);
  await drawer.getByRole("button", { name: "Save" }).click();
  await owner.getByRole("dialog", { name: "Haircut" }).getByRole("button", { name: "Generate claim code" }).click();
  const code = await owner.getByRole("dialog", { name: "Claim code" }).getByText(/^\d{6}$/).innerText();
  const page = await (await browser.newContext()).newPage();
  await signIn(page, "/account", `tg_e2e_${name.toLowerCase()}`, name);
  await page.getByRole("button", { name: "Claim a walk-in profile" }).click();
  await page.getByLabel("Code").fill(code);
  await page.getByRole("button", { name: "Claim", exact: true }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  return page;
}

test("an owner adds leave over two bookings and settles both", async ({ browser, page }) => {
  const run = Date.now().toString(36);
  await openBusiness(page, `tg_e2e_leave_${run}`, `Leave Salon ${run}`);
  // Playwright runs in web/.
  seed("verify-provider", `leave-salon-${run}`);
  await page.goto("/business/schedules");
  await expect(page.getByText("No opening hours yet. Customers can't book anyone.")).toBeVisible();
  await expectNoSeriousViolations(page);
  await setHours(page, "Opening hours", true);
  await setHours(page, "Hannah", false);
  await setHours(page, "David", false);

  const date = inDays(3);
  const oscar = await customerWithBooking(browser, page, `Oscar${run}`, date, "10:00");
  const sara = await customerWithBooking(browser, page, `Sara${run}`, date, "11:00");

  await page.goto("/business/schedules");
  await page.getByRole("button", { name: "Add time off, Hannah" }).click();
  const drawer = page.getByRole("dialog", { name: "Add time off" });
  await drawer.getByLabel("First day").fill(date);
  await drawer.getByLabel("Last day").fill(date);
  await expectNoSeriousViolations(page);
  await drawer.getByRole("button", { name: "Review changes" }).click();

  await expect(page.getByText("2 bookings are affected. Decide what happens to each.")).toBeVisible();
  await expect(page.getByText("Customers will be told and can cancel for free.")).toBeVisible();
  const first = page.getByRole("listitem", { name: `Oscar${run}, Haircut` });
  await expect(first.getByLabel("New staff member")).toHaveValue(/^stf_/);
  const second = page.getByRole("listitem", { name: `Sara${run}, Haircut` });
  await second.getByLabel("What happens").selectOption({ label: "Cancel the booking" });
  await page.getByRole("button", { name: "Apply changes" }).click();
  await expect(second.getByText("Required")).toBeVisible();
  await expectNoSeriousViolations(page);
  await second.getByLabel("Reason for the customer").fill("Hannah is on leave");
  await page.getByRole("button", { name: "Apply changes" }).click();
  await expect(page.getByText("Changes applied")).toBeVisible();
  await expect(page.getByRole("region", { name: "Hannah" }).getByText("Leave", { exact: true })).toBeVisible();

  // Both customers see what happened.
  await oscar.goto("/bookings");
  await oscar.getByText("Haircut").first().click();
  await expect(oscar.getByText("David").first()).toBeVisible();
  await expect(oscar.getByText("Confirmed", { exact: true }).first()).toBeVisible();
  // The worker delivers the message shortly after.
  await expect(async () => {
    await sara.goto("/inbox");
    await expect(sara.getByText("Reason: Hannah is on leave.", { exact: false })).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 10_000 });
  await oscar.context().close();
  await sara.context().close();
});
