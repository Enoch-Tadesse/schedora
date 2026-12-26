import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

import { expect, test } from "./test";

// S06: the booking flow against the seeded "Juniper Hair Studio" (go run ./cmd/seed).
// The tests share one calendar, so they run one after another.
test.describe.configure({ mode: "serial" });

const PROVIDER = "/p/juniper-hair-studio";

async function expectNoSeriousViolations(page: Page) {
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  const serious = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

/** Continues through the fake Telegram page as a fresh account. */
async function signInOnFakeTelegram(page: Page, name: string) {
  await page.getByRole("link", { name: "Continue with Telegram" }).click();
  await expect(page.getByRole("heading", { name: "Sign in with Telegram" })).toBeVisible();
  await page.getByLabel("Subject").fill(`tg_e2e_${name.toLowerCase()}_${Date.now().toString(36)}`);
  await page.getByLabel("Name").fill(name);
  await page.getByRole("button", { name: "Continue" }).click();
}

/**
 * From the business page to the review step; returns the review address. Each
 * test takes a different free time, an hour or more apart, so a cached list
 * from the test before cannot matter.
 */
async function chooseTime(page: Page, nth: number, staff?: string, added?: string): Promise<string> {
  await page.goto(PROVIDER);
  await page.getByRole("link", { name: "Book Haircut" }).click();
  await expect(page.getByRole("heading", { name: "Choose services" })).toBeVisible();
  if (added) {
    await page.getByRole("checkbox", { name: added }).check();
    await expectNoSeriousViolations(page);
  }
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page.getByRole("heading", { name: "Choose a time" })).toBeVisible();
  if (staff) {
    await page.getByLabel("Staff").selectOption(staff);
  }
  // Today may have few times left, depending on when the tests run.
  await page.getByRole("group", { name: "Day" }).getByRole("button", { name: /(1[1-9]|[2-9]\d) free$/ }).last().click();
  await page.getByRole("button", { name: /^\d+:\d\d [AP]M E[SD]T$/ }).nth(nth).click();
  await page.getByRole("button", { name: "Continue" }).click();
  await page.waitForURL(/step=review|\/sign-in/);
  const url = new URL(page.url());
  return url.pathname === "/sign-in" ? (url.searchParams.get("return_to") ?? "") : url.pathname + url.search;
}

test("a guest books through sign-in and Back leads to the business", async ({ page }) => {
  await page.goto(PROVIDER);
  await expect(page.getByRole("heading", { name: "Juniper Hair Studio" })).toBeVisible();
  await expectNoSeriousViolations(page);

  const review = await chooseTime(page, 0);
  await signInOnFakeTelegram(page, "Selam");
  await expect(page.getByRole("heading", { name: "Review and confirm" })).toBeVisible();
  expect(new URL(page.url()).pathname + new URL(page.url()).search).toBe(review);
  await expect(page.getByText("Booking for Selam")).toBeVisible();
  const confirm = page.getByRole("button", { name: "Confirm booking" });
  await expect(confirm).toBeEnabled();
  await expectNoSeriousViolations(page);
  await confirm.click();

  await page.waitForURL("**/bookings/bkg_*/created");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(/Booking confirmed|Request sent|Waiting for your deposit/);
  await expectNoSeriousViolations(page);
  await page.getByRole("link", { name: "View booking" }).click();
  await expect(page.getByText("Booked", { exact: true })).toBeVisible();
  await expectNoSeriousViolations(page);
});

test("a customer books two services in one visit", async ({ page }) => {
  await chooseTime(page, 9, undefined, "Beard trim");
  await signInOnFakeTelegram(page, "Leah");
  await expect(page.getByText("Haircut + Beard trim")).toBeVisible();
  await expectNoSeriousViolations(page);
  await page.getByRole("button", { name: "Confirm booking" }).click();
  await page.waitForURL("**/bookings/bkg_*/created");
  await expect(page.getByText("Haircut + Beard trim").first()).toBeVisible();
});

test("the second browser to confirm a time is sent back to choose another", async ({ browser }) => {
  const [first, second] = await Promise.all([browser.newContext(), browser.newContext()]);
  const [a, b] = await Promise.all([first.newPage(), second.newPage()]);
  const review = await chooseTime(a, 5, "Hannah");
  await signInOnFakeTelegram(a, "Abel");
  await b.goto(`/sign-in?return_to=${encodeURIComponent(review)}`);
  await signInOnFakeTelegram(b, "Betty");

  const confirmA = a.getByRole("button", { name: "Confirm booking" });
  const confirmB = b.getByRole("button", { name: "Confirm booking" });
  await expect(confirmA).toBeEnabled();
  await expect(confirmB).toBeEnabled();
  await confirmA.click();
  await a.waitForURL("**/bookings/bkg_*/created");

  await confirmB.click();
  await expect(b.getByText("This time is no longer available")).toBeVisible();
  await expect(b.getByRole("heading", { name: "Choose a time" })).toBeVisible();
  await expect(b.getByLabel("Staff")).toHaveValue(/^stf_/);
  await expectNoSeriousViolations(b);
  await Promise.all([first.close(), second.close()]);
});

test("a lost answer is retried with the same key and books once", async ({ page }) => {
  await chooseTime(page, 10);
  await signInOnFakeTelegram(page, "Chaltu");
  await expect(page.getByRole("button", { name: "Confirm booking" })).toBeEnabled();

  const keys: string[] = [];
  await page.route("**/v1/bookings", async (route) => {
    const request = route.request();
    if (request.method() !== "POST") {
      return route.continue();
    }
    keys.push(request.headers()["idempotency-key"] ?? "");
    if (keys.length === 1) {
      // The server books, but its answer never arrives.
      const response = await route.fetch();
      expect(response.status()).toBe(201);
      return route.abort("connectionreset");
    }
    return route.continue();
  });
  await page.getByRole("button", { name: "Confirm booking" }).click();
  await page.waitForURL("**/book/unknown");
  await expect(page.getByText("We could not confirm your booking. Check My bookings before trying again.")).toBeVisible();
  await expectNoSeriousViolations(page);
  await page.getByRole("button", { name: "Try again" }).click();
  await page.waitForURL("**/bookings/bkg_*/created");
  expect(keys).toHaveLength(2);
  expect(keys[1]).toBe(keys[0]);

  await page.goto("/bookings");
  await expect(page.locator("main li")).toHaveCount(1);
  await expectNoSeriousViolations(page);
});
