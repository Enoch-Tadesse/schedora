import type { Browser, Page } from "@playwright/test";

import { expectNoSeriousViolations, openAdmin, seed, signIn } from "./steps";
import { expect, test } from "./test";

// S10: the day of an appointment at the seeded "Foxglove Barbers". Each test
// makes its booking start 20 minutes ago and ends it, so that they can share
// the calendar one after another.
test.describe.configure({ mode: "serial" });

const unique = (name: string) => `${name}${Date.now().toString(36)}`;

/** Books an hour as a new customer and makes it start 20 minutes ago. */
async function startedBooking(page: Page, name: string): Promise<string> {
  await signIn(page, "/p/foxglove-barbers", `tg_e2e_${name.toLowerCase()}`, name);
  await page.getByRole("link", { name: "Book Hair color" }).click();
  await page.getByRole("button", { name: /^\d+:\d\d [AP]M E[SD]T$/ }).last().click();
  await page.getByRole("button", { name: "Continue" }).click();
  await page.getByRole("button", { name: "Confirm booking" }).click();
  await page.waitForURL("**/bookings/bkg_*/created");
  return /bkg_[^/]+/.exec(page.url())?.[0] ?? "";
}

/** The desk approves the request; then its time comes. */
async function openAtDesk(browser: Browser, bookingId: string, name: string): Promise<Page> {
  const desk = await (await browser.newContext()).newPage();
  await signIn(desk, "/business/requests", "tg_100002", "Priya Shah");
  await desk.getByRole("button", { name: `Approve ${name}, Hair color` }).click();
  await expect(desk.getByText("Approved", { exact: true })).toBeVisible();
  seed("start-booking", bookingId);
  await desk.goto(`/business/calendar?booking=${bookingId}`);
  await expect(desk.getByRole("dialog", { name: "Hair color" }).getByText("Confirmed", { exact: true })).toBeVisible();
  return desk;
}

// A real picture, so that the server accepts it.
const picture = {
  name: "receipt.png",
  mimeType: "image/png",
  buffer: Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==", "base64"),
};

test("a missed customer disputes it with a file and an admin decides", async ({ browser, page }) => {
  const name = unique("Maya");
  const id = await startedBooking(page, name);
  const desk = await openAtDesk(browser, id, name);
  await desk.getByRole("button", { name: "No-show" }).click();
  const dialog = desk.getByRole("dialog", { name: "Mark as missed" });
  await expect(dialog.getByText("can dispute it for 48 hours", { exact: false })).toBeVisible();
  await dialog.getByLabel("Reason shown to the customer").fill("Did not come");
  await expectNoSeriousViolations(desk);
  await dialog.getByRole("button", { name: "Mark as missed" }).click();
  await expect(desk.getByRole("dialog", { name: "Hair color" }).getByText("Missed", { exact: true })).toBeVisible();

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

  // An admin reads the claim, opens the file and sides with the customer.
  const admin = await openAdmin(browser, unique("d"));
  await admin.getByRole("link", { name: /^Disputes/ }).click();
  await admin.getByRole("link", { name: `${name} at Foxglove Barbers` }).click();
  await expect(admin.getByText("I was there and the work was done.")).toBeVisible();
  const evidence = await admin.getByRole("link", { name: "Document 1" }).getAttribute("href");
  expect((await admin.request.get(evidence ?? "")).status()).toBe(200);
  await expectNoSeriousViolations(admin);
  await admin.getByLabel(/^The customer attended/).check();
  await admin.getByLabel("Note, shown to the customer").fill("The photo shows you at the salon.");
  await admin.getByRole("button", { name: "Decide" }).click();
  await expect(admin.getByText("Case decided")).toBeVisible();
  await expect(admin.getByRole("link", { name: `${name} at Foxglove Barbers` })).toHaveCount(0);
  await admin.context().close();

  await page.goto(`/bookings/${id}`);
  await expect(page.getByText("You attended, so the penalty is removed.")).toBeVisible();
  await expect(page.getByText("The photo shows you at the salon.")).toBeVisible();
  await page.goto("/account");
  await expect(page.getByRole("region", { name: "Penalties" }).getByText("Decided in your favour")).toBeVisible();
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
  const clock = new Intl.DateTimeFormat("en-GB", { timeZone: "America/New_York", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  await dialog.getByLabel("New end time").fill(clock.format(end));
  await dialog.getByLabel("Reason shown to the customer").fill("You came 20 minutes late");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(desk.getByText("New end time saved")).toBeVisible();
  await expect(desk.getByText("Service shortened")).toBeVisible();
  await desk.getByRole("button", { name: "Complete", exact: true }).click();
  await expect(desk.getByRole("dialog", { name: "Hair color" }).getByText("Completed", { exact: true }).first()).toBeVisible();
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
  const panel = desk.getByRole("dialog", { name: "Hair color" });
  await expect(panel.getByText("The customer reported a problem. An admin will decide.")).toBeVisible();
  await expect(panel.getByRole("button", { name: "No-show" })).toHaveCount(0);
  await expectNoSeriousViolations(desk);
  await panel.getByRole("button", { name: "Complete", exact: true }).click();
  await expect(panel.getByText("Completed", { exact: true }).first()).toBeVisible();
  await desk.context().close();
});
