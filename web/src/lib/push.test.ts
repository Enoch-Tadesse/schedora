import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { json, ok, stubFetch } from "../test/harness";
import { pushState, refreshDevice, turnOff, turnOn } from "./push";

const SUBS = "/v1/me/push-subscriptions";
const IPHONE = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X)";

/** A browser with one push manager. */
function browser(permission: NotificationPermission, answer: NotificationPermission = permission) {
  const state = { permission, subscription: null as null | { toJSON: () => unknown; unsubscribe: () => Promise<boolean> } };
  const make = () => ({
    toJSON: () => ({ endpoint: "https://push.localhost/send/a", keys: { p256dh: "p", auth: "s" } }),
    unsubscribe: async () => {
      state.subscription = null;
      return true;
    },
  });
  const subscribe = vi.fn<(options: PushSubscriptionOptionsInit) => Promise<unknown>>(async () => (state.subscription = make()));
  const registration = { pushManager: { getSubscription: async () => state.subscription, subscribe } };
  vi.stubGlobal("PushManager", vi.fn());
  vi.stubGlobal("Notification", {
    get permission() {
      return state.permission;
    },
    requestPermission: async () => (state.permission = answer),
  });
  Object.defineProperty(navigator, "serviceWorker", {
    configurable: true,
    value: { ready: Promise.resolve(registration), getRegistration: async () => registration },
  });
  return { state, subscribe };
}

function api() {
  const mock = stubFetch({
    "/v1/push/vapid-public-key": () => ok({ key: "AQID" }),
    [SUBS]: () => json(201, { success: true, data: { id: "psb_1" } }),
    [`${SUBS}/psb_1`]: () => ok({}),
  });
  return () => mock.mock.calls.filter(([u]) => String(u).startsWith(SUBS)).map(([u, init]) => `${init?.method} ${String(u)}`);
}

beforeEach(() => vi.stubGlobal("matchMedia", () => ({ matches: false })));
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  Reflect.deleteProperty(navigator, "serviceWorker");
});

it("subscribes, saves the browser, and removes both again", async () => {
  const { state, subscribe } = browser("default", "granted");
  const calls = api();
  expect(await pushState()).toBe("off");
  expect(await turnOn()).toBe("on");
  expect(subscribe.mock.calls[0]?.[0]).toMatchObject({ userVisibleOnly: true, applicationServerKey: new Uint8Array([1, 2, 3]) });
  expect(await pushState()).toBe("on");
  await turnOff();
  expect(state.subscription).toBeNull();
  expect(await pushState()).toBe("off");
  expect(calls()).toEqual([`POST ${SUBS}`, `DELETE ${SUBS}/psb_1`]);
});

it("is still off when the server did not save the browser", async () => {
  const { state } = browser("default", "granted");
  stubFetch({
    "/v1/push/vapid-public-key": () => ok({ key: "AQID" }),
    [SUBS]: () => json(500, { success: false, error: { code: "INTERNAL", message: "internal server error", details: {} } }),
  });
  await expect(turnOn()).rejects.toThrow();
  expect(state.subscription).toBeNull();
  expect(await pushState()).toBe("off");
});

it("does nothing when the person refuses", async () => {
  browser("default", "denied");
  const calls = api();
  expect(await turnOn()).toBe("refused");
  expect(await pushState()).toBe("denied");
  expect(calls()).toEqual([]);
});

describe("on a visit", () => {
  it("saves the subscription again, and replaces one the browser dropped", async () => {
    const { state, subscribe } = browser("granted");
    const calls = api();
    await refreshDevice();
    expect(calls()).toEqual([]); // never turned on here
    await turnOn();
    await refreshDevice();
    state.subscription = null;
    await refreshDevice();
    expect(subscribe).toHaveBeenCalledTimes(2);
    expect(calls()).toHaveLength(3);
  });
});

it("asks iPhone users to install first, unless they did", async () => {
  vi.spyOn(navigator, "userAgent", "get").mockReturnValue(IPHONE);
  expect(await pushState()).toBe("install");
  vi.stubGlobal("matchMedia", () => ({ matches: true }));
  browser("default");
  expect(await pushState()).toBe("off");
});

it("says when a browser has no push at all", async () => {
  expect(await pushState()).toBe("unsupported");
});
