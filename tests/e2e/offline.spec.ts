import type { Page } from "@playwright/test";

import { expectNoSeriousViolations, signIn } from "./steps";
import { expect, test } from "./test";

/** Everything the app keeps in IndexedDB, as text. */
const stored = (page: Page) =>
  page.evaluate(async () => {
    const open = <T,>(request: IDBRequest<T>) =>
      new Promise<T>((resolve, reject) => {
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error);
      });
    const db = await open(indexedDB.open("schedora-offline"));
    const rows = await open(db.transaction("calendars").objectStore("calendars").getAll());
    db.close();
    return JSON.stringify(rows);
  });

// AC-081, US-048: the front desk keeps its last calendar when the connection drops.
test("the last loaded calendar stays readable without a connection until sign-out", async ({ page, context }) => {
  const name = `Offline${Date.now().toString(36)}`;
  // A day of its own for each run on the same database.
  const day = new Date(Date.now() + (20 + ((Math.floor(Date.now() / 1000) + 37 * test.info().repeatEachIndex) % 300)) * 86_400_000).toISOString().slice(0, 10);
  await signIn(page, `/business/calendar?date=${day}`, "tg_100002", "Priya Shah");
  await page.getByRole("button", { name: "New booking", exact: true }).click();
  const drawer = page.getByRole("dialog", { name: "New booking" });
  await drawer.getByLabel("Name").fill(name);
  await drawer.getByLabel("Phone").fill("+12125550188");
  await drawer.getByLabel("Service").selectOption({ label: "Shave" });
  await drawer.getByLabel("Staff").selectOption({ label: "Leah" });
  await drawer.getByLabel("Time").fill("12:00");
  await drawer.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("dialog", { name: "Shave" })).toBeVisible();
  await page.goto(`/business/calendar?date=${day}`);
  await expect(page.getByRole("button", { name: new RegExp(name) })).toBeVisible();
  await expect.poll(() => stored(page)).toContain(name);
  expect(await stored(page)).not.toContain("777888");
  await page.evaluate(() => navigator.serviceWorker.ready.then(() => undefined));

  // The connection drops on the open page: it stays, to look at only.
  await context.setOffline(true);
  const banner = page.getByText("You're offline. Showing the last loaded information. Changes are turned off.");
  await expect(banner).toBeVisible();
  await expect(page.getByText(name)).toBeVisible();
  await expect(page.getByRole("button", { name: new RegExp(name) })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "New booking", exact: true })).toHaveCount(0);

  // Opened again without a connection, on a day that was never loaded.
  await page.goto("/business/calendar");
  await expect(banner).toBeVisible();
  await expect(page.getByText(name)).toBeVisible();
  await expect(page.getByText(/^Foxglove Barbers, as of /)).toBeVisible();
  await expect(page.locator("main").getByRole("button")).toHaveCount(0);
  await expectNoSeriousViolations(page);

  // Back online the page reloads its data by itself.
  await context.setOffline(false);
  await expect(banner).toBeHidden();
  await expect(page.getByRole("button", { name: "New booking", exact: true })).toBeVisible();

  await page.getByRole("button", { name: "Menu" }).click();
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("link", { name: "Sign in" })).toBeVisible();
  expect(await stored(page)).toBe("[]");
});
