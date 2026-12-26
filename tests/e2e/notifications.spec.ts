import { createDecipheriv, createECDH, hkdfSync, randomBytes, type ECDH } from "node:crypto";

import AxeBuilder from "@axe-core/playwright";
import type { BrowserContext, Page, Worker } from "@playwright/test";

import { expect, test } from "./test";

// S12: pushes from the worker through the fake push service to the service
// worker. Chromium has no push service of its own here, so the subscription is
// made by the test, which then decrypts each message as a browser would and
// hands it to the service worker.
test.describe.configure({ mode: "serial" });
// The headless shell refuses notifications whatever permission is granted.
test.use({ channel: "chromium" });

const ORIGIN = "http://127.0.0.1:4173";
const FAKE_PUSH = process.env.FAKEPUSH_URL ?? "http://127.0.0.1:8091";

async function expectNoSeriousViolations(page: Page) {
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  const serious = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(serious.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

async function signIn(page: Page, returnTo: string, subject: string, name: string) {
  await page.goto(`/sign-in?return_to=${encodeURIComponent(returnTo)}`);
  await page.getByRole("link", { name: "Continue with Telegram" }).click();
  await page.getByLabel("Subject").fill(subject);
  await page.getByLabel("Name").fill(name);
  await page.getByRole("button", { name: "Continue" }).click();
}

interface Payload {
  title: string;
  body: string;
  deep_link: string;
}

class Device {
  private readonly key: ECDH = createECDH("prime256v1");
  private readonly secret = randomBytes(16);
  private readonly name = `e2e-${randomBytes(8).toString("hex")}`;
  private read = 0;

  /** Lets the page subscribe with this device's keys. */
  async attach(context: BrowserContext) {
    this.key.generateKeys();
    await context.grantPermissions(["notifications"], { origin: ORIGIN });
    await context.addInitScript(
      ([endpoint, p256dh, auth]) => {
        const flag = "e2e-subscribed";
        const subscription = {
          endpoint,
          toJSON: () => ({ endpoint, keys: { p256dh, auth } }),
          unsubscribe: async () => {
            sessionStorage.removeItem(flag);
            return true;
          },
        };
        PushManager.prototype.subscribe = async () => {
          sessionStorage.setItem(flag, "yes");
          return subscription as unknown as PushSubscription;
        };
        PushManager.prototype.getSubscription = async () =>
          (sessionStorage.getItem(flag) ? subscription : null) as unknown as PushSubscription | null;
      },
      [`https://push.localhost/send/${this.name}`, this.key.getPublicKey("base64url"), this.secret.toString("base64url")] as const,
    );
  }

  /** The next message the push service holds for this device, decrypted (RFC 8291). */
  async next(): Promise<string> {
    let bodies: string[] = [];
    await expect(async () => {
      const res = await fetch(`${FAKE_PUSH}/messages/${this.name}`);
      const messages = (await res.json()) as Array<{ body: string }>;
      bodies = messages.map((m) => m.body);
      expect(bodies.length).toBeGreaterThan(this.read);
    }).toPass({ timeout: 20_000 });
    return this.open(Buffer.from(bodies[this.read++] ?? "", "base64"));
  }

  private open(body: Buffer): string {
    const salt = body.subarray(0, 16);
    const keyEnd = 21 + (body[20] ?? 0);
    const sender = body.subarray(21, keyEnd);
    const info = Buffer.concat([Buffer.from("WebPush: info\0"), this.key.getPublicKey(), sender]);
    const ikm = Buffer.from(hkdfSync("sha256", this.key.computeSecret(sender), this.secret, info, 32));
    const derive = (label: string, n: number) => Buffer.from(hkdfSync("sha256", ikm, salt, `Content-Encoding: ${label}\0`, n));
    const cipher = createDecipheriv("aes-128-gcm", derive("aes128gcm", 16), derive("nonce", 12));
    cipher.setAuthTag(body.subarray(-16));
    const plain = Buffer.concat([cipher.update(body.subarray(keyEnd, -16)), cipher.final()]);
    return plain.subarray(0, plain.lastIndexOf(2)).toString("utf8");
  }
}

async function serviceWorker(context: BrowserContext): Promise<Worker> {
  return context.serviceWorkers()[0] ?? (await context.waitForEvent("serviceworker"));
}

interface Recording {
  shownTitles?: Map<string, string>;
}

/**
 * Has the service worker record what it has shown, by tag. Asking the browser
 * instead (getNotifications) while a notification is on its way loses it:
 * Chromium then drops from its list whatever is not on the screen yet.
 */
async function record(page: Page) {
  const worker = await serviceWorker(page.context());
  await worker.evaluate(() => {
    const scope = globalThis as unknown as ServiceWorkerGlobalScope & Recording;
    if (scope.shownTitles) {
      return;
    }
    const titles = new Map<string, string>();
    scope.shownTitles = titles;
    const show = scope.registration.showNotification.bind(scope.registration);
    scope.registration.showNotification = async (title, options) => {
      await show(title, options);
      titles.set(options?.tag ?? "", title);
    };
  });
}

/** Hands a decrypted message to the page's service worker, as the browser's push client does. */
async function deliver(page: Page, data: string) {
  // Unlike the push client, the protocol drops messages for a worker that is still activating.
  await expect
    .poll(() => page.evaluate(async () => (await navigator.serviceWorker.ready).active?.state))
    .toBe("activated");
  await record(page);
  const cdp = await page.context().newCDPSession(page);
  const registered = new Promise<string>((resolve) => {
    cdp.on("ServiceWorker.workerRegistrationUpdated", ({ registrations }) => {
      const found = registrations.find((r) => r.scopeURL === `${ORIGIN}/` && !r.isDeleted);
      if (found) {
        resolve(found.registrationId);
      }
    });
  });
  await cdp.send("ServiceWorker.enable");
  await cdp.send("ServiceWorker.deliverPushMessage", { origin: ORIGIN, registrationId: await registered, data });
  await cdp.detach();
}

/** The titles on the screen, once they are really there. */
async function shown(page: Page): Promise<string[]> {
  const worker = await serviceWorker(page.context());
  return worker.evaluate(() => [...((globalThis as unknown as Recording).shownTitles?.values() ?? [])]);
}

/** Taps the notification, or one of its buttons. */
async function tap(page: Page, title: string, action = "") {
  const worker = await serviceWorker(page.context());
  await worker.evaluate(
    async ([wanted, button]) => {
      const scope = globalThis as unknown as ServiceWorkerGlobalScope;
      const notification = (await scope.registration.getNotifications()).find((n) => n.title === wanted);
      if (!notification) {
        throw new Error(`no notification "${wanted}"`);
      }
      scope.dispatchEvent(new NotificationEvent("notificationclick", { notification, action: button }));
    },
    [title, action] as const,
  );
}

test("a customer turns reminders on and hears from the business", async ({ browser, page, context }) => {
  test.slow(); // two people, and pushes that go through the worker
  const name = `Tigist${Date.now().toString(36)}`;
  const phone = new Device();
  await phone.attach(context);
  await signIn(page, "/p/foxglove-barbers", `tg_e2e_${name.toLowerCase()}`, name);
  await page.getByRole("link", { name: "Book Hair color" }).click();
  await page.getByRole("button", { name: /^\d+:\d\d [AP]M E[SD]T$/ }).last().click();
  await page.getByRole("button", { name: "Continue" }).click();
  await page.getByRole("button", { name: "Confirm booking" }).click();

  // BKG-07 explains before anything is asked, then turns push on.
  const offer = page.getByRole("dialog", { name: "Turn on reminders" });
  await expect(offer).toBeVisible();
  await expectNoSeriousViolations(page);
  await offer.getByRole("button", { name: "Allow reminders" }).click();
  await expect(page.getByText("Reminders are on")).toBeVisible();
  const bookingId = /bkg_[^/]+/.exec(page.url())?.[0] ?? "";

  // The front desk gets the request on its phone and approves it there.
  const desk = await browser.newContext();
  const deskPhone = new Device();
  await deskPhone.attach(desk);
  const deskPage = await desk.newPage();
  await signIn(deskPage, "/account", "tg_100002", "Priya Shah");
  await deskPage.getByRole("button", { name: "Turn on reminders" }).click();
  await deskPage.getByRole("button", { name: "Allow reminders" }).click();
  await expect(deskPage.getByRole("button", { name: "Turn off" })).toBeVisible();

  // Priya subscribed after that request, so the customer asks again.
  await page.goto("/p/foxglove-barbers");
  await page.getByRole("link", { name: "Book Shave" }).click();
  // Another day: a customer cannot have two appointments at once.
  await page.getByRole("group", { name: "Day" }).getByRole("button", { name: /free$/ }).nth(1).click();
  await page.getByRole("button", { name: /^\d+:\d\d [AP]M E[SD]T$/ }).last().click();
  await page.getByRole("button", { name: "Continue" }).click();
  await page.getByRole("button", { name: "Confirm booking" }).click();
  await page.waitForURL("**/bookings/bkg_*/created");
  await expect(page.getByRole("dialog")).toHaveCount(0); // offered once per device
  const secondId = /bkg_[^/]+/.exec(page.url())?.[0] ?? "";
  let request = await deskPhone.next();
  while (!request.includes(name)) {
    request = await deskPhone.next(); // from another test's customer
  }
  await deliver(deskPage, request);
  await expect.poll(() => shown(deskPage)).toEqual(["Booking request"]);
  await tap(deskPage, "Booking request", "approve");
  await expect.poll(() => shown(deskPage)).toEqual(["Approved"]);
  await page.goto(`/bookings/${secondId}`);
  await expect(page.getByText("Confirmed", { exact: true })).toBeVisible();
  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "Add to calendar" }).click();
  expect((await download).suggestedFilename()).toBe("appointment.ics");

  // A second tap on the same request finds it answered.
  await deliver(deskPage, request);
  await expect.poll(() => shown(deskPage)).toContain("Booking request");
  await tap(deskPage, "Booking request", "decline");
  await expect(deskPage.getByText("This request was already handled or the link expired")).toBeVisible();

  // The desk cancels; the customer hears at once, whatever the hour.
  await deskPage.goto(`/business/calendar?booking=${secondId}`);
  await deskPage.getByRole("button", { name: "Cancel booking" }).click();
  const dialog = deskPage.getByRole("dialog", { name: "Cancel booking" });
  await dialog.getByRole("textbox").fill("The barber is ill");
  await dialog.getByRole("button", { name: "Cancel booking" }).click();
  let cancelled = await phone.next();
  while (!cancelled.includes("cancelled by the business")) {
    cancelled = await phone.next(); // the confirmation, outside quiet hours
  }
  const payload = JSON.parse(cancelled) as Payload;
  expect(payload).toMatchObject({ title: "Booking cancelled by the business", deep_link: `/bookings/${secondId}` });
  expect(payload.body).toContain("The barber is ill");
  await page.goto("/");
  await deliver(page, cancelled);
  await expect.poll(() => shown(page)).toEqual(["Booking cancelled by the business"]);
  await tap(page, "Booking cancelled by the business");
  await page.waitForURL(`**/bookings/${secondId}`);
  await expect(page.getByText("The barber is ill").first()).toBeVisible();

  // The inbox has it all; opening an entry marks it read.
  await page.goto("/inbox");
  await expect(page.getByRole("link", { name: /Booking confirmed/ })).toBeVisible();
  await expectNoSeriousViolations(page);
  await page.getByRole("button", { name: "Mark all read" }).click();
  await expect(page.getByRole("button", { name: "Mark all read" })).toHaveCount(0);
  await page.getByRole("link", { name: /Booking confirmed/ }).click();
  await page.waitForURL(`**/bookings/${secondId}`);

  await page.goto(`/bookings/${bookingId}`);
  await page.getByRole("button", { name: "Cancel booking" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Cancel booking" }).click();
  await desk.close();
});

test("a tap opens in the window of a first visit", async ({ page, context }) => {
  await context.grantPermissions(["notifications"], { origin: ORIGIN });
  await page.goto("/"); // the service worker does not control this page yet
  await expect(page.getByRole("heading", { name: "Book a time without calling" })).toBeVisible();
  expect(await page.evaluate(() => navigator.serviceWorker.controller)).toBeNull();
  await deliver(
    page,
    JSON.stringify({ notification_id: "ntf_first", title: "Reminder", body: "Tomorrow", deep_link: "/search", tag: "first", receipt_token: "none", actions: [] }),
  );
  await expect.poll(() => shown(page)).toEqual(["Reminder"]);
  await tap(page, "Reminder");
  await page.waitForURL("**/search");
});

test("the desk sees whom it has to call", async ({ browser, page }) => {
  const name = `Kebede${Date.now().toString(36)}`;
  await signIn(page, "/p/foxglove-barbers", `tg_e2e_${name.toLowerCase()}`, name);
  await page.getByRole("link", { name: "Book Shave" }).click();
  await page.getByRole("button", { name: /^\d+:\d\d [AP]M E[SD]T$/ }).last().click();
  await page.getByRole("button", { name: "Continue" }).click();
  await page.getByRole("button", { name: "Confirm booking" }).click();
  await page.waitForURL("**/bookings/bkg_*/created");

  const desk = await (await browser.newContext()).newPage();
  await signIn(desk, "/business/requests", "tg_100002", "Priya Shah");
  await desk.getByRole("button", { name: `Decline ${name}, Shave` }).click();
  await desk.getByRole("dialog").getByRole("textbox").fill("Closed that day");
  await desk.getByRole("dialog").getByRole("button", { name: "Decline" }).click();
  await expect(async () => {
    await desk.goto("/business/notifications/failed");
    await expect(desk.getByText(name)).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 20_000 });
  await expectNoSeriousViolations(desk);
  await desk.getByRole("listitem").filter({ hasText: name }).getByRole("link", { name: "Open booking" }).click();
  await expect(desk.getByRole("dialog", { name: "Shave" }).getByText("Declined", { exact: true }).first()).toBeVisible();
});
