import { expectNoSeriousViolations } from "./steps";
import { expect, test } from "./test";

test("a visitor opens a demo account on the sign-in page itself", async ({ page }) => {
  await page.goto("/sign-in");
  await expect(page.getByRole("link", { name: "Continue with Telegram" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Continue with Google" })).toBeVisible();
  await page.getByRole("button", { name: /Front desk/ }).waitFor();
  await expectNoSeriousViolations(page);

  await page.getByRole("button", { name: /Front desk/ }).click();
  await page.waitForURL("**/business/calendar");
  await expect(page.getByRole("button", { name: "New booking" }).first()).toBeVisible();
});
