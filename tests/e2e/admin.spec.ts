import { expectNoSeriousViolations, openAdmin, openBusiness, setHours } from "./steps";
import { expect, test } from "./test";

// S17: a new business is checked by an admin and then takes bookings.

const pdf = (name: string) => ({ name, mimeType: "application/pdf", buffer: Buffer.from("%PDF-1.4\n%%EOF\n") });

test("a business completes its setup, is approved on the second try and can be booked", async ({ browser, page }) => {
  test.slow();
  const run = Date.now().toString(36);
  const name = `Admin Salon ${run}`;
  await openBusiness(page, `tg_e2e_applicant_${run}`, name);
  await page.goto("/business/schedules");
  await setHours(page, "Opening hours");
  await setHours(page, "Hana");

  await page.goto("/business/setup");
  await expect(page.getByText("5 of 8 done")).toBeVisible();
  await expectNoSeriousViolations(page);
  await page.getByRole("main").getByRole("link", { name: "Application" }).click();
  await page.locator('input[type="file"]').setInputFiles([pdf("licence.pdf")]);
  await expect(page.getByText("licence.pdf", { exact: true })).toBeVisible();
  await expectNoSeriousViolations(page);
  await page.getByRole("button", { name: "Send application" }).click();
  await expect(page.getByText("Under review", { exact: true })).toBeVisible();

  const admin = await openAdmin(browser, run);
  // The queue tabs with their counts fit a small phone.
  await admin.setViewportSize({ width: 360, height: 740 });
  await expect.poll(() => admin.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  await expectNoSeriousViolations(admin);
  await admin.getByRole("link", { name }).click();
  await expect(admin.getByText("Next to the Bole post office")).toBeVisible();
  await admin.getByLabel("Reason, shown to the owner").fill("The owner's ID is missing.");
  await admin.getByRole("checkbox", { name: "Owner ID" }).check();
  await expectNoSeriousViolations(admin);
  await admin.getByRole("button", { name: "Reject" }).click();
  await expect(admin.getByText("Application rejected")).toBeVisible();

  await page.reload();
  await expect(page.getByText("The owner's ID is missing.")).toBeVisible();
  await page.locator('input[type="file"]').setInputFiles([pdf("licence.pdf"), pdf("id.pdf")]);
  await expect(page.getByText("id.pdf", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Send again" }).click();
  await expect(page.getByText("Under review", { exact: true })).toBeVisible();

  await admin.reload();
  await admin.getByRole("link", { name }).click();
  await admin.getByLabel("Reason, shown to the owner").fill("Documents match the business.");
  await admin.getByRole("button", { name: "Approve" }).click();
  await expect(admin.getByText("Business approved")).toBeVisible();
  await admin.context().close();

  await page.reload();
  await expect(page.getByText(/Customers can find and book you\./)).toBeVisible();
  await page.goto("/business/link");
  await expect(page.getByRole("img", { name: `QR code for ${name}` })).toBeVisible();
  await expectNoSeriousViolations(page);

  // Anyone with the link can book now.
  const guest = await (await browser.newContext()).newPage();
  await guest.goto(`/p/admin-salon-${run}`);
  await guest.getByRole("link", { name: "Book Haircut" }).click();
  await expect(guest.getByRole("button", { name: /^\d+:\d\d [AP]M EAT$/ }).first()).toBeVisible();
  await guest.context().close();
});
