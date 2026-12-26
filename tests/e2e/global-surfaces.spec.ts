import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

import { expect, test } from "./test";

// S03: GLB-03 offline, GLB-06 not found, GLB-07 server error, with axe on the status pages (S03-AC5).

async function expectNoSeriousViolations(page: Page) {
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  const serious = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

test("an unknown address shows GLB-06 with a way home", async ({ page }) => {
  await page.goto("/no/such/page");
  await expect(page.getByRole("heading", { name: "We couldn't find that page." })).toBeVisible();
  await expect(page.getByRole("link", { name: "Go home" })).toHaveAttribute("href", "/");
  await expectNoSeriousViolations(page);
});

test("a server error on a page read shows GLB-07 with the request ID", async ({ page }) => {
  await page.route("**/v1/me", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        success: true,
        data: {
          id: "usr_01",
          display_name: "Daniel Rivera",
          phone_e164: null,
          phone_verified: false,
          email: null,
          email_verified: false,
          platform_role: "customer",
          account_status: "active",
          totp_enrolled: false,
          marketing_opt_in: false,
          identities: [],
          created_at: "2026-06-01T12:00:00Z",
        },
      }),
    }),
  );
  await page.route("**/v1/me/memberships*", (route) =>
    route.fulfill({
      status: 500,
      contentType: "application/json",
      headers: { "X-Request-ID": "req-e2e-500" },
      body: JSON.stringify({ success: false, error: { code: "INTERNAL_ERROR", message: "internal server error" } }),
    }),
  );
  await page.goto("/business/calendar");
  await expect(page.getByRole("heading", { name: "Something went wrong on our side." })).toBeVisible();
  await expect(page.getByText("req-e2e-500")).toBeVisible();
  await expect(page.getByRole("button", { name: "Retry" })).toBeVisible();
  await expectNoSeriousViolations(page);
});

test("going offline shows GLB-03 and coming back hides it", async ({ page, context }) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await context.setOffline(true);
  const banner = page.getByText("You're offline. Showing the last loaded information. Changes are turned off.");
  await expect(banner).toBeVisible();
  await context.setOffline(false);
  await expect(banner).toBeHidden();
});
