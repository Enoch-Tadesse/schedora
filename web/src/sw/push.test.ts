import { describe, expect, it } from "vitest";

import { actionPaths, afterAction, appPath, isAppAddress, readPush } from "./push";

const message = {
  notification_id: "ntf_1", title: "Booking request", body: "Selam: Haircut", deep_link: "/business/requests?business=prv_1",
  tag: "bkg_1-approval_request", receipt_token: "r",
};

it("reads complete payloads only", () => {
  expect(readPush(message)).toEqual(message);
  for (const bad of [null, "x", {}, { ...message, title: "" }, { ...message, deep_link: 3 }]) {
    expect(readPush(bad)).toBeNull();
  }
});

it("opens paths of this app only", () => {
  const origin = "https://schedora.test";
  expect(appPath("/bookings/bkg_1", origin)).toBe("/bookings/bkg_1");
  expect(appPath("/business/calendar?booking=bkg_1#x", origin)).toBe("/business/calendar?booking=bkg_1");
  for (const bad of ["https://evil.test/", "//evil.test", "/\\evil.test", "javascript:alert(1)", "", "bookings"]) {
    expect(appPath(bad, origin)).toBe("/inbox");
  }
});

it("calls notification actions only, under the app's own origin", () => {
  const action = (name: string, url: string) => ({ action: name, title: name, url });
  expect(
    actionPaths({
      ...message,
      actions: [
        action("approve", "https://api.schedora.test/v1/notification-actions/a_-1"),
        action("decline", "https://api.schedora.test/v1/me/sessions"),
        action("other", "nonsense"),
      ],
    }),
  ).toEqual({ approve: "/v1/notification-actions/a_-1" });
  expect(actionPaths(message)).toEqual({});
});

it("opens a notification in a window of the app, not in a picture's tab", () => {
  for (const path of ["/", "/bookings/bkg_1?x=1", "/p/qr", "/search"]) {
    expect(isAppAddress(`https://schedora.test${path}`)).toBe(true);
  }
  for (const path of ["/qr/my-shop.png", "/media/att_1", "/v1/me"]) {
    expect(isAppAddress(`https://schedora.test${path}`)).toBe(false);
  }
});

describe("after an answer (UFS 5.10)", () => {
  const path = "/business/requests?business=prv_1";
  it.each([
    ["approve", 200, { show: "Approved" }],
    ["decline", 200, { show: "Declined" }],
    ["approve", 410, { open: `${path}&notice=handled` }],
    ["approve", 409, { open: `${path}&notice=handled` }],
    ["approve", 401, { open: path }],
    ["approve", 0, { open: path }],
  ])("%s with %i", (action, status, want) => {
    expect(afterAction(action, status, path)).toEqual(want);
  });
});
