// Registers the service worker (production builds only) and drives the
// update flow behind GLB-05: a waiting worker raises "Update available";
// Update activates it and reloads the same address.

import { Workbox } from "workbox-window";

export interface ServiceWorkerHooks {
  onWaiting: () => void;
}

const INSTALL_WAIT_MS = 10_000;
const CONTROL_WAIT_MS = 5_000;

let workbox: Workbox | null = null;

export function registerServiceWorker(hooks: ServiceWorkerHooks): void {
  if (!import.meta.env.PROD || typeof navigator === "undefined" || !("serviceWorker" in navigator)) {
    return;
  }
  workbox = new Workbox("/sw.js", { scope: "/" });
  workbox.addEventListener("waiting", hooks.onWaiting);
  void workbox.register().catch(() => {
    // Without a service worker the app still works online; nothing to tell the user.
  });
}

function reload() {
  window.location.reload();
}

function waitForInstalled(registration: ServiceWorkerRegistration): Promise<ServiceWorker | null> {
  return new Promise((resolve) => {
    const installing = registration.installing;
    if (!installing) {
      resolve(registration.waiting);
      return;
    }
    const timer = setTimeout(() => resolve(registration.waiting), INSTALL_WAIT_MS);
    installing.addEventListener("statechange", () => {
      if (installing.state === "installed" || installing.state === "redundant") {
        clearTimeout(timer);
        resolve(registration.waiting);
      }
    });
  });
}

/** Activates the newest version and reloads the current address. */
export async function applyServiceWorkerUpdate(): Promise<void> {
  if (typeof navigator === "undefined" || !("serviceWorker" in navigator)) {
    reload();
    return;
  }
  const registration = await navigator.serviceWorker.getRegistration();
  if (!registration) {
    reload();
    return;
  }
  await registration.update().catch(() => undefined);
  const waiting = registration.waiting ?? (await waitForInstalled(registration));
  if (!waiting) {
    // No newer worker could be installed; drop the cached shell so the reload fetches a fresh one.
    await registration.unregister();
    reload();
    return;
  }
  navigator.serviceWorker.addEventListener("controllerchange", reload, { once: true });
  waiting.postMessage({ type: "SKIP_WAITING" });
  setTimeout(reload, CONTROL_WAIT_MS);
}
