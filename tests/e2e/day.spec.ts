import { execFileSync } from "node:child_process";

import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Browser, type Page } from "@playwright/test";

// S10: the day of an appointment at the seeded "Piassa Barbers". Each test
// makes its booking start 20 minutes ago and ends it, so that they can share
// the calendar one after another.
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

const unique = (name: string) => `${name}${Date.now().toString(36)}`;

/** Books an hour as a new customer and makes it start 20 minutes ago. */
async function startedBooking(page: Page, name: string): Promise<string> {
  await signIn(page, "/p/piassa-barbers", `tg_e2e_${name.toLowerCase()}`, name);
  await page.getByRole("link", { name: "Book Hair colour" }).click();
  await page.getByRole("button", { name: /^\d+:\d\d [AP]M EAT$/ }).last().click();
  await page.getByRole("button", { name: "Continue" }).click();
  await page.getByRole("button", { name: "Confirm booking" }).click();
  await page.waitForURL("**/bookings/bkg_*/created");
  return /bkg_[^/]+/.exec(page.url())?.[0] ?? "";
}

/** The desk approves the request; then its time comes. */
async function openAtDesk(browser: Browser, bookingId: string, name: string): Promise<Page> {
  const desk = await (await browser.newContext()).newPage();
  await signIn(desk, "/business/requests", "tg_100002", "Meron Alemu");
  await desk.getByRole("button", { name: `Approve ${name}, Hair colour` }).click();
  await expect(desk.getByText("Approved", { exact: true })).toBeVisible();
  // Playwright runs in web/.
  execFileSync("go", ["run", "./cmd/seed", "start-booking", bookingId], { cwd: ".." });
  await desk.goto(`/business/calendar?booking=${bookingId}`);
  await expect(desk.getByRole("dialog", { name: "Hair colour" }).getByText("Confirmed", { exact: true })).toBeVisible();
  return desk;
}

// A real picture, so that the server accepts it.
const picture = {
  name: "receipt.png",
  mimeType: "image/png",
  buffer: Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==", "base64"),
};

test("a missed customer disputes it with a file", async ({ browser, page }) => {
  const name = unique("Rahel");
  const id = await startedBooking(page, name);
  const desk = await openAtDesk(browser, id, name);
  await desk.getByRole("button", { name: "No-show" }).click();
  const dialog = desk.getByRole("dialog", { name: "Mark as missed" });
  await expect(dialog.getByText("can dispute it for 48 hours", { exact: false })).toBeVisible();
  await dialog.getByLabel("Reason shown to the customer").fill("Did not come");
  await expectNoSeriousViolations(desk);
  await dialog.getByRole("button", { name: "Mark as missed" }).click();
  await expect(desk.getByRole("dialog", { name: "Hair colour" }).getByText("Missed", { exact: true })).toBeVisible();

  await page.goto(`/bookings/${id}`);
  await expect(page.getByText(/You can dispute this until .* Time left: 4[78] hours\./)).toBeVisible();
  await expectNoSeriousViolations(page);
  await page.getByRole("link", { name: "Dispute this" }).click();
  await page.getByLabel("I attended and was served").check();
  await page.getByLabel("Explanation").fill("I was there and the work was done.");
  await page.locator('input[type="file"]').setInputFiles([
    { name: "photo.png", mimeType: "image/png", buffer: Buffer.from("MZ not a picture") },
  ]);
  await expect(page.getByText("photo.png is not a JPEG, PNG or PDF file")).toBeVisible();
  await page.locator('input[type="file"]').setInputFiles([picture]);
  await expect(page.getByText("receipt.png", { exact: true })).toBeVisible();
  await expectNoSeriousViolations(page);
  await page.getByRole("button", { name: "Submit" }).click();
  await expect(page.getByText("Dispute open", { exact: true })).toBeVisible();
  await expectNoSeriousViolations(page);

  // The stored file opens for its uploader, straight from the object store.
  const { items } = (await (await page.request.get(`/v1/bookings/${id}/disputes`)).json()).data;
  const file = await page.request.get(`/v1/attachments/${items[0].attachment_ids[0]}`);
  expect(file.status()).toBe(200);
  expect(file.headers()["content-type"]).toBe("image/png");

  await page.goto("/account");
  const penalties = page.getByRole("region", { name: "Penalties" });
  await expect(penalties.getByText(/^Counts from .* unless you dispute it$/)).toBeVisible();
  await expectNoSeriousViolations(page);
  await desk.context().close();
});

test("a late customer arrives and the service is shortened", async ({ browser, page }) => {
  const name = unique("Biruk");
  const id = await startedBooking(page, name);
  const desk = await openAtDesk(browser, id, name);
  await desk.getByRole("button", { name: "Arrived" }).click();
  await expect(desk.getByText("Arrival recorded")).toBeVisible();
  await desk.getByRole("button", { name: "Late outcome" }).click();
  const dialog = desk.getByRole("dialog", { name: "Late outcome" });
  await expect(dialog.getByText("The price stays the same.")).toBeVisible();
  await expectNoSeriousViolations(desk);
  const end = new Date(Date.now() + 15 * 60_000);
  const clock = new Intl.DateTimeFormat("en-GB", { timeZone: "Africa/Addis_Ababa", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  await dialog.getByLabel("New end time").fill(clock.format(end));
  await dialog.getByLabel("Reason shown to the customer").fill("You came 20 minutes late");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(desk.getByText("New end time saved")).toBeVisible();
  await expect(desk.getByText("Service shortened")).toBeVisible();
  await desk.getByRole("button", { name: "Complete" }).click();
  await expect(desk.getByRole("dialog", { name: "Hair colour" }).getByText("Completed", { exact: true }).first()).toBeVisible();
  await desk.context().close();
});

test("an open report keeps the business from marking a no-show", async ({ browser, page }) => {
  const name = unique("Saba");
  const id = await startedBooking(page, name);
  const desk = await openAtDesk(browser, id, name);
  await desk.getByRole("button", { name: "No-show" }).click();
  const dialog = desk.getByRole("dialog", { name: "Mark as missed" });
  await dialog.getByLabel("Reason shown to the customer").fill("Did not come");

  await page.goto(`/bookings/${id}`);
  await page.getByRole("link", { name: "Report a problem with this appointment" }).click();
  await page.getByLabel("What went wrong?").fill("The door was locked and nobody answered.");
  await expectNoSeriousViolations(page);
  await page.getByRole("button", { name: "Submit" }).click();
  await expect(page.getByText("Report open", { exact: true })).toBeVisible();

  await dialog.getByRole("button", { name: "Mark as missed" }).click();
  await expect(dialog.getByText("The customer reported a problem. An admin will decide.")).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).click();
  await desk.reload();
  const panel = desk.getByRole("dialog", { name: "Hair colour" });
  await expect(panel.getByText("The customer reported a problem. An admin will decide.")).toBeVisible();
  await expect(panel.getByRole("button", { name: "No-show" })).toHaveCount(0);
  await expectNoSeriousViolations(desk);
  await panel.getByRole("button", { name: "Complete" }).click();
  await expect(panel.getByText("Completed", { exact: true }).first()).toBeVisible();
  await desk.context().close();
});
