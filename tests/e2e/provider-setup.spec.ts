import { createHmac } from "node:crypto";
import { expect, test, type Page } from "@playwright/test";

function base32Decode(secret: string): Buffer {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  const cleaned = secret.replace(/=+$/, "").replace(/\s+/g, "").toUpperCase();
  let bits = 0;
  let value = 0;
  const out: number[] = [];
  for (const ch of cleaned) {
    const idx = alphabet.indexOf(ch);
    if (idx === -1) throw new Error(`Invalid base32 char: ${ch}`);
    value = (value << 5) | idx;
    bits += 5;
    if (bits >= 8) {
      out.push((value >>> (bits - 8)) & 0xff);
      bits -= 8;
    }
  }
  return Buffer.from(out);
}

function generateTotp(secret: string): string {
  const counter = Math.floor(Date.now() / 1000 / 30);
  const buf = Buffer.alloc(8);
  buf.writeBigUInt64BE(BigInt(counter));
  const hmac = createHmac("sha1", base32Decode(secret)).update(buf).digest();
  const offset = (hmac[hmac.length - 1] ?? 0) & 0x0f;
  const code =
    (((hmac[offset] ?? 0) & 0x7f) << 24) |
    (((hmac[offset + 1] ?? 0) & 0xff) << 16) |
    (((hmac[offset + 2] ?? 0) & 0xff) << 8) |
    ((hmac[offset + 3] ?? 0) & 0xff);
  return String(code % 1_000_000).padStart(6, "0");
}

/** Signs in through the fake Telegram page as a fresh account, so runs never share users. */
async function signInAs(page: Page, returnTo: string, subject: string, name: string) {
  await page.goto(`/sign-in?return_to=${encodeURIComponent(returnTo)}`);
  await page.getByRole("link", { name: "Continue with Telegram" }).click();
  await expect(page.getByRole("heading", { name: "Sign in with Telegram" })).toBeVisible();
  await page.getByLabel("Subject").fill(subject);
  await page.getByLabel("Name").fill(name);
  await page.getByRole("button", { name: "Continue" }).click();
}

// S04-AC6: create a business, enroll TOTP, add a service with an option,
// create a policy and set it as default, invite a receptionist who accepts and
// sees the provider area without TOTP.
test("owner sets up a business and a receptionist joins without two-step verification", async ({ browser, page }) => {
  const run = Date.now().toString(36);
  const businessName = `E2E Salon ${run}`;

  // PRV-01, signed in as a new owner.
  await signInAs(page, "/business/new", `tg_e2e_owner_${run}`, "Selam Owner");
  await page.waitForURL("**/business/new");
  await page.getByLabel("Business name").fill(businessName);
  await expect(page.getByLabel("Booking link name")).toHaveValue(`e2e-salon-${run}`);
  await page.getByLabel("Business phone").fill("+251911000111");
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page.getByText("Step 2 of 2")).toBeVisible();
  await page.getByLabel("Latitude").fill("9.0108");
  await page.getByLabel("Longitude").fill("38.7613");
  await page.getByLabel("Landmark directions").fill("Next to the Bole post office");
  await page.getByLabel("Sub-city").fill("Bole");
  await page.getByRole("button", { name: "Create business" }).click();

  // AUTH-03: the new owner sets up TOTP, then lands on the setup checklist.
  await page.waitForURL("**/verify/setup**");
  const secret = (await page.getByTestId("totp-secret").textContent()) ?? "";
  await page.getByLabel("6-digit code").fill(generateTotp(secret));
  await page.getByRole("button", { name: "Verify" }).click();
  await page.getByRole("button", { name: "I saved these codes" }).click();
  await page.waitForURL("**/business/setup");

  // PRV-26: a staff calendar to give the service someone to do it.
  await page.goto("/business/team");
  await page.getByLabel("Staff name").fill("Hana");
  await page.getByRole("button", { name: "Add staff calendar" }).click();
  await expect(page.getByRole("heading", { name: "Hana" })).toBeVisible();

  // PRV-23: a service with an option and eligible staff.
  await page.goto("/business/services/new");
  await page.getByLabel("Name", { exact: true }).fill("Haircut");
  await page.getByLabel("Duration (minutes)").fill("45");
  await page.getByLabel("Price (birr)").fill("450");
  await page.getByRole("button", { name: "Create service" }).click();
  await expect(page.getByRole("heading", { name: "Haircut" })).toBeVisible();
  const addOption = page.getByRole("form", { name: "Add an option" });
  await addOption.getByLabel("Option name").fill("Hair wash");
  await addOption.getByLabel("Extra minutes").fill("15");
  await addOption.getByLabel("Extra price (birr)").fill("100");
  await addOption.getByRole("button", { name: "Add option" }).click();
  await expect(page.locator("main li").filter({ hasText: "Hair wash" })).toBeVisible();
  await page.getByRole("checkbox", { name: "Hana" }).check();
  await page.getByRole("button", { name: "Save staff" }).click();
  await expect(page.getByRole("button", { name: "Save staff" })).toBeDisabled();

  // PRV-24 and PRV-25: a policy version made the default.
  await page.goto("/business/policies");
  await page.getByRole("button", { name: "New version" }).click();
  const drawer = page.getByRole("dialog", { name: "New policy version" });
  await drawer.getByLabel(/Cancellation cutoff/).fill("24");
  await expect(drawer.getByRole("checkbox", { name: "Make this the default" })).toBeChecked();
  await drawer.getByRole("button", { name: "Create" }).click();
  await expect(page.locator("main li").filter({ hasText: "24 hour cutoff" }).getByText("Default")).toBeVisible();

  // The service is now bookable apart from verification-only steps.
  await page.goto("/business/services");
  const row = page.locator("main li").filter({ hasText: "Haircut" });
  await expect(row.getByText("No staff")).toHaveCount(0);
  await expect(row.getByText("No policy")).toHaveCount(0);

  // PRV-28: invite a receptionist.
  await page.goto("/business/team");
  await page.getByRole("button", { name: "Invite a member" }).click();
  const invite = page.getByRole("dialog", { name: "Invite a member" });
  await invite.getByLabel("Role").selectOption("receptionist");
  await invite.getByRole("button", { name: "Create link" }).click();
  const inviteUrl = await page.getByRole("dialog", { name: "Invite link" }).getByLabel("Link").inputValue();
  const invitePath = new URL(inviteUrl).pathname;

  // PRV-29: the receptionist joins and reaches the provider area without TOTP.
  const other = await browser.newContext();
  const receptionist = await other.newPage();
  await signInAs(receptionist, invitePath, `tg_e2e_reception_${run}`, "Meron Receptionist");
  await expect(receptionist.getByRole("heading", { name: `Join ${businessName}` })).toBeVisible();
  await receptionist.getByRole("button", { name: "Join" }).click();
  await receptionist.waitForURL("**/business/calendar");
  await receptionist.goto("/business/services");
  await expect(receptionist.locator("main li").filter({ hasText: "Haircut" })).toBeVisible();
  expect(receptionist.url()).not.toContain("/verify");
  await other.close();
});
