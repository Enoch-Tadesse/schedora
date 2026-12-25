import { execFileSync } from "node:child_process";

import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Browser, type Page } from "@playwright/test";

import { generateTotp } from "./totp";

// S13: an owner puts a staff member on leave and settles the bookings under
// it. The business is new, so no other spec shares its calendar.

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

/** The date in Addis Ababa, some days from now. */
const inDays = (n: number) => new Date(Date.now() + 3 * 3_600_000 + n * 86_400_000).toISOString().slice(0, 10);

async function openBusiness(page: Page, run: string) {
  await signIn(page, "/business/new", `tg_e2e_leave_${run}`, "Selam Owner");
  await page.getByLabel("Business name").fill(`Leave Salon ${run}`);
  await page.getByLabel("Business phone").fill("+251911000111");
  await page.getByRole("button", { name: "Continue" }).click();
  await page.getByLabel("Latitude").fill("9.0108");
  await page.getByLabel("Longitude").fill("38.7613");
  await page.getByLabel("Landmark directions").fill("Next to the Bole post office");
  await page.getByLabel("Sub-city").fill("Bole");
  await page.getByRole("button", { name: "Create business" }).click();
  await page.waitForURL("**/verify/setup**");
  const secret = (await page.getByTestId("totp-secret").textContent()) ?? "";
  await page.getByLabel("6-digit code").fill(generateTotp(secret));
  await page.getByRole("button", { name: "Verify" }).click();
  await page.getByRole("button", { name: "I saved these codes" }).click();
  await page.waitForURL("**/business/setup");

  await page.goto("/business/team");
  for (const name of ["Hana", "Dawit"]) {
    await page.getByLabel("Staff name").fill(name);
    await page.getByRole("button", { name: "Add staff calendar" }).click();
    await expect(page.getByRole("heading", { name })).toBeVisible();
    await page.goto("/business/team");
  }
  await page.goto("/business/services/new");
  await page.getByLabel("Name", { exact: true }).fill("Haircut");
  await page.getByLabel("Duration (minutes)").fill("45");
  await page.getByLabel("Price (birr)").fill("450");
  await page.getByRole("button", { name: "Create service" }).click();
  await expect(page.getByRole("heading", { name: "Haircut" })).toBeVisible();
  await page.getByRole("checkbox", { name: "Hana" }).check();
  await page.getByRole("checkbox", { name: "Dawit" }).check();
  await page.getByRole("button", { name: "Save staff" }).click();
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Save staff" })).toBeDisabled();
  await page.goto("/business/policies");
  await page.getByRole("button", { name: "New version" }).click();
  const drawer = page.getByRole("dialog", { name: "New policy version" });
  await drawer.getByLabel(/Cancellation cutoff/).fill("24");
  await drawer.getByRole("button", { name: "Create" }).click();
  await expect(page.locator("main li").filter({ hasText: "24 hour cutoff" }).getByText("Default")).toBeVisible();
}

/** Every weekday from 9:00 to 17:00, reviewed and applied. */
async function setHours(page: Page, name: string, first: boolean) {
  await page.getByRole("button", { name: `Edit weekly hours, ${name}` }).click();
  const drawer = page.getByRole("dialog", { name: name === "Opening hours" ? name : `Working hours of ${name}` });
  for (const day of ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"]) {
    await drawer.getByRole("button", { name: `Add hours, ${day}` }).click();
  }
  if (first) {
    await expectNoSeriousViolations(page);
  }
  await drawer.getByRole("button", { name: "Review changes" }).click();
  await expect(page.getByText("No bookings are affected.")).toBeVisible();
  await page.getByRole("button", { name: "Apply changes" }).click();
  await expect(page.getByRole("region", { name }).getByText("09:00 – 17:00")).toHaveCount(7);
}

/** A walk-in with Hana that its customer then claims. */
async function customerWithBooking(browser: Browser, owner: Page, name: string, date: string, time: string): Promise<Page> {
  await owner.goto(`/business/calendar?date=${date}`);
  await owner.getByRole("button", { name: "New booking", exact: true }).click();
  const drawer = owner.getByRole("dialog", { name: "New booking" });
  await drawer.getByLabel("Name").fill(name);
  await drawer.getByLabel("Service").selectOption({ label: "Haircut" });
  await drawer.getByLabel("Staff").selectOption({ label: "Hana" });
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
  await openBusiness(page, run);
  // Playwright runs in web/.
  execFileSync("go", ["run", "./cmd/seed", "verify-provider", `leave-salon-${run}`], { cwd: ".." });
  await page.goto("/business/schedules");
  await expect(page.getByText("No opening hours yet. Customers can't book anyone.")).toBeVisible();
  await expectNoSeriousViolations(page);
  await setHours(page, "Opening hours", true);
  await setHours(page, "Hana", false);
  await setHours(page, "Dawit", false);

  const date = inDays(3);
  const abebe = await customerWithBooking(browser, page, `Abebe${run}`, date, "10:00");
  const sara = await customerWithBooking(browser, page, `Sara${run}`, date, "11:00");

  await page.goto("/business/schedules");
  await page.getByRole("button", { name: "Add time off, Hana" }).click();
  const drawer = page.getByRole("dialog", { name: "Add time off" });
  await drawer.getByLabel("First day").fill(date);
  await drawer.getByLabel("Last day").fill(date);
  await expectNoSeriousViolations(page);
  await drawer.getByRole("button", { name: "Review changes" }).click();

  await expect(page.getByText("2 bookings are affected. Decide what happens to each.")).toBeVisible();
  await expect(page.getByText("Customers will be told and can cancel for free.")).toBeVisible();
  const first = page.getByRole("listitem", { name: `Abebe${run}, Haircut` });
  await expect(first.getByLabel("New staff member")).toHaveValue(/^stf_/);
  const second = page.getByRole("listitem", { name: `Sara${run}, Haircut` });
  await second.getByLabel("What happens").selectOption({ label: "Cancel the booking" });
  await page.getByRole("button", { name: "Apply changes" }).click();
  await expect(second.getByText("Required")).toBeVisible();
  await expectNoSeriousViolations(page);
  await second.getByLabel("Reason for the customer").fill("Hana is on leave");
  await page.getByRole("button", { name: "Apply changes" }).click();
  await expect(page.getByText("Changes applied")).toBeVisible();
  await expect(page.getByRole("region", { name: "Hana" }).getByText("Leave", { exact: true })).toBeVisible();

  // Both customers see what happened.
  await abebe.goto("/bookings");
  await abebe.getByText("Haircut").first().click();
  await expect(abebe.getByText("Dawit").first()).toBeVisible();
  await expect(abebe.getByText("Confirmed", { exact: true }).first()).toBeVisible();
  // The worker delivers the message shortly after.
  await expect(async () => {
    await sara.goto("/inbox");
    await expect(sara.getByText("Reason: Hana is on leave.", { exact: false })).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 10_000 });
  await abebe.context().close();
  await sara.context().close();
});
