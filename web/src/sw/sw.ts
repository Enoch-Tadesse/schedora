/// <reference lib="webworker" />
// Service worker: precaches the app shell and serves it for navigations so the
// app opens on a poor connection, and shows pushes (GLB-08). API responses are
// never cached here; the page itself keeps the last calendar (offlineCalendar.ts).

import { cleanupOutdatedCaches, createHandlerBoundToURL, precacheAndRoute } from "workbox-precaching";
import { NavigationRoute, registerRoute } from "workbox-routing";

import { actionPaths, afterAction, appPath, isAppAddress, NOT_THE_APP, readPush, type NotificationData, type PushMessage } from "./push";

interface PrecacheEntry {
  url: string;
  revision: string | null;
}

declare const self: ServiceWorkerGlobalScope & { __WB_MANIFEST: PrecacheEntry[] };

cleanupOutdatedCaches();
precacheAndRoute(self.__WB_MANIFEST);

registerRoute(
  new NavigationRoute(createHandlerBoundToURL("/index.html"), { denylist: NOT_THE_APP }),
);

// The page asks a waiting worker to take over when the user presses Update (GLB-05).
self.addEventListener("message", (event: ExtendableMessageEvent) => {
  const data: unknown = event.data;
  if (typeof data === "object" && data !== null && (data as { type?: unknown }).type === "SKIP_WAITING") {
    void self.skipWaiting();
  }
});

const ICON = "/icon.svg";

function post(path: string, body?: unknown): Promise<Response> {
  return fetch(path, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json", "X-Schedora-Client": "web" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
}

/** Options that browsers know and TypeScript's library does not list. */
interface ShownOptions extends NotificationOptions {
  renotify?: boolean;
  actions?: Array<{ action: string; title: string }>;
}

async function show(message: PushMessage): Promise<void> {
  const actions = actionPaths(message);
  const data: NotificationData = {
    id: message.notification_id,
    path: appPath(message.deep_link, self.location.origin),
    actions,
  };
  // A second copy of a push replaces the first one silently (AC-067).
  const shown = await self.registration.getNotifications({ tag: message.tag });
  const copy = shown.some((n) => (n.data as NotificationData | undefined)?.id === data.id);
  const options: ShownOptions = {
    body: message.body,
    tag: message.tag,
    icon: ICON,
    renotify: !copy,
    silent: copy || undefined,
    data,
    actions: (message.actions ?? []).filter((a) => a.action in actions).map(({ action, title }) => ({ action, title })),
  };
  await self.registration.showNotification(message.title, options);
  await post("/v1/push-receipts", { receipt_token: message.receipt_token }).catch(() => undefined);
}

function parse(event: PushEvent): PushMessage | null {
  try {
    return readPush(event.data?.json());
  } catch {
    return null;
  }
}

self.addEventListener("push", (event: PushEvent) => {
  const message = parse(event);
  // Browsers want every push to be shown, even one that cannot be read.
  event.waitUntil(
    message
      ? show(message)
      : self.registration.showNotification("Schedora", { body: "You have a new notification.", icon: ICON, data: { id: "", path: "/inbox", actions: {} } }),
  );
});

/** Opens a path in the app: in the window that is there, also one from before this worker, or a new one. */
async function open(path: string): Promise<void> {
  const windows = (await self.clients.matchAll({ type: "window", includeUncontrolled: true })).filter((w) => isAppAddress(w.url));
  const window = windows.find((w) => w.visibilityState === "visible") ?? windows[0];
  if (!window) {
    await self.clients.openWindow(path);
    return;
  }
  await window.focus().catch(() => undefined);
  window.postMessage({ type: "OPEN", path });
}

async function answer(title: string, action: string, data: NotificationData, tag: string): Promise<void> {
  const address = data.actions[action];
  const status = address ? await post(address, { action }).then((r) => r.status, () => 0) : 0;
  const next = afterAction(action, status, data.path);
  if ("show" in next) {
    await self.registration.showNotification(next.show, { body: title, tag, icon: ICON, silent: true, data: { ...data, actions: {} } });
    return;
  }
  await open(next.open);
}

self.addEventListener("notificationclick", (event: NotificationEvent) => {
  const { notification, action } = event;
  const data = (notification.data ?? { id: "", path: "/inbox", actions: {} }) as NotificationData;
  notification.close();
  event.waitUntil(
    action
      ? answer(notification.body, action, data, notification.tag)
      : Promise.all([
          open(data.path),
          // Opening marks it read; when the session has to be renewed first, the inbox does it.
          data.id ? post(`/v1/me/notifications/${encodeURIComponent(data.id)}/read`).catch(() => undefined) : undefined,
        ]),
  );
});
