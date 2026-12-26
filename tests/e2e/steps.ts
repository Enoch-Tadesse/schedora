import { execFileSync } from "node:child_process";

import AxeBuilder from "@axe-core/playwright";
import { expect, type Browser, type Page } from "@playwright/test";

import { generateTotp } from "./totp";

// Steps that several specs take.

/** Runs a development command of cmd/seed; Playwright runs in web/. */
export function seed(...args: string[]) {
  execFileSync("go", ["run", "./cmd/seed", ...args], { cwd: ".." });
}

export async function expectNoSeriousViolations(page: Page) {
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  const serious = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

export async function signIn(page: Page, returnTo: string, subject: string, name: string) {
  await page.goto(`/sign-in?return_to=${encodeURIComponent(returnTo)}`);
  await page.getByRole("link", { name: "Continue with Telegram" }).click();
  await page.getByLabel("Subject").fill(subject);
  await page.getByLabel("Name").fill(name);
  await page.getByRole("button", { name: "Continue" }).click();
}

/** Sets up two-step verification where the app asks for it. */
async function enrollTwoStep(page: Page) {
  await page.waitForURL("**/verify/setup**");
  const secret = (await page.getByTestId("totp-secret").textContent()) ?? "";
  await page.getByLabel("6-digit code").fill(generateTotp(secret));
  await page.getByRole("button", { name: "Verify" }).click();
  await page.getByRole("button", { name: "I saved these codes" }).click();
}

/** Registers a business with two staff, a haircut and a policy, all through the screens. */
export async function openBusiness(page: Page, subject: string, businessName: string) {
  await signIn(page, "/business/new", subject, "Selam Owner");
  await page.getByLabel("Business name").fill(businessName);
  await page.getByLabel("Business phone").fill("+251911000111");
  await page.getByRole("button", { name: "Continue" }).click();
  await page.getByLabel("Latitude").fill("9.0108");
  await page.getByLabel("Longitude").fill("38.7613");
  await page.getByLabel("Landmark directions").fill("Next to the Bole post office");
  await page.getByLabel("Sub-city").fill("Bole");
  await page.getByRole("button", { name: "Create business" }).click();
  await enrollTwoStep(page);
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
export async function setHours(page: Page, name: string, checkAccessibility = false) {
  await page.getByRole("button", { name: `Edit weekly hours, ${name}` }).click();
  const drawer = page.getByRole("dialog", { name: name === "Opening hours" ? name : `Working hours of ${name}` });
  for (const day of ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"]) {
    await drawer.getByRole("button", { name: `Add hours, ${day}` }).click();
  }
  if (checkAccessibility) {
    await expectNoSeriousViolations(page);
  }
  await drawer.getByRole("button", { name: "Review changes" }).click();
  await expect(page.getByText("No bookings are affected.")).toBeVisible();
  await page.getByRole("button", { name: "Apply changes" }).click();
  await expect(page.getByRole("region", { name }).getByText("09:00 – 17:00")).toHaveCount(7);
}

/** A new admin in a browser of their own, past two-step verification. */
export async function openAdmin(browser: Browser, run: string): Promise<Page> {
  const subject = `tg_e2e_admin_${run}`;
  seed("make-admin", subject);
  const page = await (await browser.newContext()).newPage();
  await signIn(page, "/admin", subject, "Tsion Admin");
  await enrollTwoStep(page);
  await expect(page.getByRole("heading", { name: "Queues" })).toBeVisible();
  return page;
}
