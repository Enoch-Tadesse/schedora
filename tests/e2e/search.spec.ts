import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

import { expect, test } from "./test";

// S15: a guest finds the seeded "Bole Hair Studio" (go run ./cmd/seed).

async function expectNoSeriousViolations(page: Page) {
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  const serious = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

/** Map tiles come from outside; tests do not need them. */
async function withoutTiles(page: Page): Promise<string[]> {
  const asked: string[] = [];
  await page.route("https://tile.openstreetmap.org/**", (route) => {
    asked.push(route.request().url());
    return route.abort();
  });
  return asked;
}

const studio = (page: Page) => page.getByRole("listitem").filter({ has: page.getByRole("heading", { name: "Bole Hair Studio" }) });

test("a guest searches, filters, opens a business and starts a booking", async ({ page }) => {
  const tiles = await withoutTiles(page);
  await page.goto("/");
  await expectNoSeriousViolations(page);
  await page.getByRole("button", { name: "Salon", exact: true }).click();
  await page.getByLabel("Sub-city in Addis Ababa").fill("bole");
  await expectNoSeriousViolations(page);
  await page.getByRole("button", { name: "Bole", exact: true }).click();

  await expect(page).toHaveURL(/\/search\?category=salon&lat=.+&lng=/);
  await expect(studio(page)).toContainText("From ETB 200");
  await expectNoSeriousViolations(page);

  // Only the matching service counts for the price.
  await page.getByRole("button", { name: "Filters" }).click();
  await page.getByLabel("Service name").fill("braids");
  await expectNoSeriousViolations(page);
  await page.getByRole("button", { name: "Apply" }).click();
  await expect(studio(page)).toContainText("From ETB 2,500");
  await page.getByRole("button", { name: "Filters" }).click();
  await page.getByLabel("Highest price (birr)").fill("100");
  await page.getByRole("button", { name: "Apply" }).click();
  await expect(page.getByRole("heading", { name: "No businesses match." })).toBeVisible();
  await expectNoSeriousViolations(page);

  // The address holds the search: Back brings the results again.
  await page.goBack();
  await page.goBack();
  await expect(studio(page)).toContainText("From ETB 200");

  await page.getByRole("link", { name: "Bole Hair Studio", exact: true }).click();
  await expect(page.getByRole("region", { name: "Map of Bole Hair Studio" })).toBeVisible();
  await expect.poll(() => tiles.length).toBeGreaterThan(0);
  await expectNoSeriousViolations(page);
  await page.goBack();

  // The earliest time leads straight to choosing it.
  await studio(page).getByRole("link", { name: /^Book Bole Hair Studio, / }).click();
  await expect(page.getByRole("heading", { name: "Choose a time" })).toBeVisible();
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page).toHaveURL(/\/sign-in/);
});

// S15-AC4, NFR-027. The app itself has a budget of its own (NFR-004): this
// counts what the page adds once the app is on the device.
test("low-bandwidth mode loads no images or maps and stays under 100 KB", async ({ page }) => {
  await page.addInitScript(() => Object.defineProperty(navigator, "connection", { value: { saveData: true } }));
  const tiles = await withoutTiles(page);
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Book a time without calling" })).toBeVisible();
  await page.evaluate(() => navigator.serviceWorker.ready);

  const devtools = await page.context().newCDPSession(page);
  await devtools.send("Network.enable");
  let bytes = 0;
  const kinds: string[] = [];
  devtools.on("Network.responseReceived", (e) => kinds.push(e.type));
  devtools.on("Network.loadingFinished", (e) => {
    bytes += e.encodedDataLength;
  });
  await page.goto("/search?category=salon&lat=8.995&lng=38.79");
  await expect(studio(page)).toBeVisible();
  expect(bytes).toBeLessThan(100_000);
  await page.getByRole("link", { name: "Bole Hair Studio", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Finding the business" })).toBeVisible();
  await expect(page.getByRole("region", { name: /^Map of/ })).toHaveCount(0);
  await page.waitForLoadState("networkidle");
  expect(bytes).toBeLessThan(100_000);
  expect(kinds).not.toContain("Image");
  expect(tiles).toEqual([]);
});
