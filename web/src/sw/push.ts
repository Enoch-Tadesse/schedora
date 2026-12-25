// What the service worker does with a push and with a tap on it (GLB-08).
// It is separate from sw.ts so that it can be tested without a worker.

export interface PushMessage {
  notification_id: string;
  title: string;
  body: string;
  deep_link: string;
  tag: string;
  receipt_token: string;
  actions?: Array<{ action: string; title: string; url: string }>;
}

export interface NotificationData {
  id: string;
  path: string;
  /** Address to call per button. */
  actions: Record<string, string>;
}

const isText = (v: unknown): v is string => typeof v === "string" && v !== "";

/** Reads a push payload; anything unexpected gives null. */
export function readPush(raw: unknown): PushMessage | null {
  if (typeof raw !== "object" || raw === null) {
    return null;
  }
  const m = raw as Record<string, unknown>;
  return [m.notification_id, m.title, m.body, m.deep_link, m.tag, m.receipt_token].every(isText) ? (raw as PushMessage) : null;
}

/** A path of this app, or the inbox for anything that leads elsewhere. */
/** Addresses on the app's origin that are not the app: the API, pictures and tools. */
export const NOT_THE_APP = [/^\/v1\//, /^\/media\//, /^\/qr\//, /^\/swagger/, /^\/healthz/, /^\/readyz/];

export function isAppAddress(url: string): boolean {
  const { pathname } = new URL(url);
  return !NOT_THE_APP.some((other) => other.test(pathname));
}

export function appPath(link: string, origin: string): string {
  if (!/^\/(?![/\\])/.test(link)) {
    return "/inbox";
  }
  try {
    const url = new URL(link, origin);
    return url.origin === origin ? url.pathname + url.search : "/inbox";
  } catch {
    return "/inbox";
  }
}

const ACTION_PATH = /^\/v1\/notification-actions\/[\w-]+$/;

/** The app reaches the API under its own origin, so only the path of a button's address counts. */
export function actionPaths(message: PushMessage): Record<string, string> {
  const out: Record<string, string> = {};
  for (const a of message.actions ?? []) {
    try {
      const { pathname } = new URL(a.url);
      if (ACTION_PATH.test(pathname)) {
        out[a.action] = pathname;
      }
    } catch {
      // A button without a usable address is not shown.
    }
  }
  return out;
}

export type AfterAction = { show: string } | { open: string };

/** Where an answer from a notification leads (UFS §5.10). */
export function afterAction(action: string, status: number, path: string): AfterAction {
  if (status === 200) {
    return { show: action === "approve" ? "Approved" : "Declined" };
  }
  if (status === 409 || status === 410) {
    return { open: `${path}${path.includes("?") ? "&" : "?"}notice=handled` };
  }
  // 401: the page asks for the code. Anything else: the request is still there.
  return { open: path };
}
