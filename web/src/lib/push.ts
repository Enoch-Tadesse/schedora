// Push on this browser: what is possible, turning it on and off (UFS J-C06).

import { deviceKeys, readDevice, writeDevice } from "./device";
import { forgetCalendars } from "./offlineCalendar";
import { notificationApi } from "./notificationApi";

/**
 * on, off: as it says. denied: the browser refuses until its settings change.
 * install: an iPhone gives push only to an app on the Home Screen.
 */
export type PushState = "on" | "off" | "denied" | "install" | "unsupported";

const WORKER_WAIT_MS = 10_000;

function onIPhone(): boolean {
  // An iPad reports itself as a Mac, but a Mac has no touch screen.
  return /iPhone|iPad|iPod/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);
}

function onHomeScreen(): boolean {
  return (
    (navigator as Navigator & { standalone?: boolean }).standalone === true ||
    window.matchMedia?.("(display-mode: standalone)").matches === true
  );
}

function supported(): boolean {
  return "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;
}

async function current(): Promise<PushSubscription | null> {
  const registration = await navigator.serviceWorker.getRegistration();
  return (await registration?.pushManager.getSubscription()) ?? null;
}

export async function pushState(): Promise<PushState> {
  if (onIPhone() && !onHomeScreen()) {
    return "install";
  }
  if (!supported()) {
    return "unsupported";
  }
  if (Notification.permission === "denied") {
    return "denied";
  }
  return Notification.permission === "granted" && (await current()) ? "on" : "off";
}

function platform(): "android" | "ios" | "desktop" {
  if (onIPhone()) {
    return "ios";
  }
  return /Android/.test(navigator.userAgent) ? "android" : "desktop";
}

function bytes(base64url: string): Uint8Array<ArrayBuffer> {
  const binary = atob(base64url.replaceAll("-", "+").replaceAll("_", "/"));
  return Uint8Array.from(binary, (c) => c.charCodeAt(0));
}

function worker(): Promise<ServiceWorkerRegistration> {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error("The service worker did not start.")), WORKER_WAIT_MS);
    void navigator.serviceWorker.ready.then((r) => {
      clearTimeout(timer);
      resolve(r);
    });
  });
}

async function save(subscription: PushSubscription): Promise<void> {
  const { endpoint, keys } = subscription.toJSON();
  const { id } = await notificationApi.subscribe({
    endpoint: endpoint ?? "",
    keys: { p256dh: keys?.["p256dh"] ?? "", auth: keys?.["auth"] ?? "" },
    platform: platform(),
  });
  writeDevice(deviceKeys.pushSubscription, id);
}

async function subscribe(): Promise<void> {
  const [registration, key] = await Promise.all([worker(), notificationApi.publicKey()]);
  // A subscription made for an older key cannot be reused.
  await (await registration.pushManager.getSubscription())?.unsubscribe();
  const subscription = await registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(key) });
  try {
    await save(subscription);
  } catch (err) {
    // Without the server no push arrives: the browser must not say "on".
    await subscription.unsubscribe();
    throw err;
  }
}

/** Asks for permission, then subscribes. Call it from a tap: browsers ignore other requests. */
export async function turnOn(): Promise<"on" | "refused"> {
  if ((await Notification.requestPermission()) !== "granted") {
    return "refused";
  }
  await subscribe();
  return "on";
}

/** Forgets what this browser keeps for the account, when the server has ended the session. */
export async function forgetDevice(): Promise<void> {
  await forgetCalendars();
  writeDevice(deviceKeys.pushSubscription, null);
  if (supported()) {
    await (await current())?.unsubscribe();
  }
}

/** Stops pushes to this browser, also before the next person signs in on it. */
export async function turnOff(): Promise<void> {
  const id = readDevice(deviceKeys.pushSubscription);
  await Promise.allSettled([forgetDevice(), id ? notificationApi.unsubscribe(id) : undefined]);
}

/** Once per visit: browsers replace subscriptions, and accounts change. */
export async function refreshDevice(): Promise<void> {
  if (!supported() || Notification.permission !== "granted") {
    return;
  }
  const subscription = await current();
  if (subscription) {
    await save(subscription);
  } else if (readDevice(deviceKeys.pushSubscription)) {
    await subscribe();
  }
}
