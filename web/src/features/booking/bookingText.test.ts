import { describe, expect, it } from "vitest";

import { areaText, cancellationText, directionsHref, statusLabel } from "./bookingText";

const ZONE = "Africa/Addis_Ababa";
const cutoff = "2026-06-01T07:00:00Z";
const before = new Date("2026-06-01T06:59:59Z");
const at = new Date(cutoff);

describe("booking text", () => {
  it("waits for the deposit only once the business has answered", () => {
    const b = { status: "pending", payment_status: "awaiting" } as const;
    expect(statusLabel({ ...b, awaiting_approval: true })).toBe("Requested");
    expect(statusLabel({ ...b, awaiting_approval: false })).toBe("Waiting for deposit");
  });

  it("states the free cancellation time and what follows it", () => {
    expect(cancellationText(cutoff, "strike", ZONE, before)).toBe(
      "Free cancellation until Mon, 1 Jun at 10:00 AM EAT. If you cancel later, a strike is added to your account.",
    );
    // The exact cutoff is still free, as on the server.
    expect(cancellationText(cutoff, "strike", ZONE, at)).toContain("Free cancellation until");
    expect(cancellationText(cutoff, "deposit_forfeited", ZONE, new Date(at.getTime() + 1))).toBe(
      "The free cancellation time for this appointment has passed. If you cancel now, the business keeps your deposit.",
    );
    expect(cancellationText(cutoff, "none", ZONE, at)).toBe("You can cancel without a penalty.");
  });

  it("names the woreda only when there is one", () => {
    expect(areaText("Bole", "03")).toBe("Bole, Woreda 03");
    expect(areaText("Bole", null)).toBe("Bole");
  });

  it("opens the device's own map app", () => {
    expect(directionsHref(9, 38.7, "Linux; Android 14")).toBe("geo:9,38.7?q=9,38.7");
    expect(directionsHref(9, 38.7, "iPhone")).toBe("https://maps.apple.com/?daddr=9,38.7");
    expect(directionsHref(9, 38.7, "X11; Linux")).toContain("openstreetmap.org");
  });
});
