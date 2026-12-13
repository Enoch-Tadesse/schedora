import { createHmac } from "node:crypto";
import { expect, test } from "@playwright/test";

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

test("guest signs in with Telegram via AUTH-01, links Google, enrolls TOTP, revokes session, and signs out", async ({
  browser,
  page,
}) => {
  // 1. Guest -> AUTH-01 -> fake Telegram -> returns to /account signed in.
  await page.goto("/sign-in?return_to=%2Faccount");
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await page.getByRole("link", { name: "Continue with Telegram" }).click();

  await expect(page.getByRole("heading", { name: "Sign in with Telegram" })).toBeVisible();
  await page.getByRole("button", { name: "Continue" }).click();

  await page.waitForURL("**/account");
  await expect(page.getByRole("heading", { name: "Account" })).toBeVisible();
  await expect(page.getByLabel("Name")).toHaveValue("Abebe Kebede");
  await expect(page.getByText("Verified through Telegram")).toBeVisible();

  // 2. Link Google to the Telegram account, then unlink so the persona remains clean.
  await page.getByRole("link", { name: "Link" }).click();
  await expect(page.getByRole("heading", { name: "Sign in with Google" })).toBeVisible();
  await page.getByRole("button", { name: "Continue" }).click();

  await page.waitForURL("**/account");
  await expect(page.getByText("Linked", { exact: true }).first()).toBeVisible();
  const googleItem = page.locator("main li").filter({ hasText: "Google" });
  await googleItem.getByRole("button", { name: "Unlink" }).click();
  await googleItem.getByRole("button", { name: "Confirm unlink" }).click();
  await expect(page.getByText("Unlinked", { exact: true })).toBeVisible();

  // 3. TOTP enrollment with recovery codes modal.
  await page.goto("/verify/setup?return_to=%2Faccount");
  await expect(page.getByRole("heading", { name: "Set up two-step verification" })).toBeVisible();
  const secretEl = page.getByTestId("totp-secret");
  await expect(secretEl).toBeVisible();
  const secret = (await secretEl.textContent()) ?? "";
  expect(secret.length).toBeGreaterThanOrEqual(16);

  await page.getByLabel("6-digit code").fill(generateTotp(secret));
  await page.getByRole("button", { name: "Verify" }).click();

  const dialog = page.getByRole("dialog", { name: "Recovery codes" });
  await expect(dialog).toBeVisible();
  await expect(dialog.locator("li")).toHaveCount(10);
  await page.getByRole("button", { name: "I saved these codes" }).click();
  await page.waitForURL("**/account");
  await expect(page.getByText("Enabled", { exact: true })).toBeVisible();

  // 4. Second device session gets revoked from Devices page -> redirected to /sign-in?notice=session_revoked.
  const secondContext = await browser.newContext();
  const secondPage = await secondContext.newPage();
  await secondPage.goto("/sign-in?return_to=%2Faccount");
  await secondPage.getByRole("link", { name: "Continue with Telegram" }).click();
  await secondPage.getByRole("button", { name: "Continue" }).click();
  await secondPage.waitForURL("**/account");

  await page.getByRole("link", { name: "Signed-in devices" }).click();
  await page.waitForURL("**/account/devices");
  const otherDeviceItem = page.locator("main li").filter({ hasNotText: "This device" });
  await otherDeviceItem.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByText("Device signed out")).toBeVisible();

  // Drop only sch_at on second device so its next request hits POST /v1/auth/refresh -> 401 SESSION_REVOKED.
  const existing = await secondContext.cookies();
  await secondContext.clearCookies();
  await secondContext.addCookies(existing.filter((c) => c.name !== "sch_at"));
  await secondPage.goto("/account");
  await secondPage.waitForURL("**/sign-in?notice=session_revoked");
  await expect(secondPage.getByText("You were signed out. Sign in again.")).toBeVisible();
  await secondContext.close();

  // 5. Sign out remaining current device.
  await page.locator("main li").filter({ hasText: "This device" }).getByRole("button", { name: "Sign out" }).click();
  await page.waitForURL("**/");
  await expect(page.getByRole("link", { name: "Sign in" })).toBeVisible();
});

test("cancelled OIDC sign-in shows Sign-in was cancelled.", async ({ page }) => {
  await page.goto("/sign-in");
  await page.getByRole("link", { name: "Continue with Google" }).click();

  await expect(page.getByRole("heading", { name: "Sign in with Google" })).toBeVisible();
  await page.getByRole("link", { name: "Cancel" }).click();

  await expect(page.getByText("Sign-in was cancelled.")).toBeVisible();
  await expect(page.getByRole("link", { name: "Try again" })).toHaveAttribute("href", "/sign-in");
});
