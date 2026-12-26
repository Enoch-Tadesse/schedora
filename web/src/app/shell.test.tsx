import { useState } from "react";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Field } from "../components/Field";
import { IncidentBanner, type Incident } from "../components/IncidentBanner";
import { SmartImage } from "../components/SmartImage";
import { useLeaveConfirmation } from "../hooks/useLeaveConfirmation";
import type { Membership, User } from "../lib/api";
import { applyServiceWorkerUpdate, registerServiceWorker, type ServiceWorkerHooks } from "../sw/register";
import { apiError, ok, renderApp, renderScreen, stubFetch } from "../test/harness";
import "../test/pages";
import { useTopMessage } from "./contexts";
import { TOP_MESSAGE_MS } from "./providers";

vi.mock("../sw/register", () => ({
  registerServiceWorker: vi.fn(),
  applyServiceWorkerUpdate: vi.fn(),
}));

function user(overrides: Partial<User> = {}): User {
  return {
    id: "usr_01",
    display_name: "Abebe Kebede",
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
    ...overrides,
  };
}

function membership(role: Membership["role"], name = "Selam Salon", id = "prv_1"): Membership {
  return {
    id: `mem_${id}`,
    provider: { id, slug: name.toLowerCase().replace(/\s+/g, "-"), name, status: "verified" },
    role,
    staff_id: role === "staff" ? "stf_1" : null,
  };
}

let swHooks: ServiceWorkerHooks | null = null;

beforeEach(() => {
  swHooks = null;
  vi.mocked(registerServiceWorker).mockImplementation((hooks) => {
    swHooks = hooks;
  });
  vi.mocked(applyServiceWorkerUpdate).mockReset();
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("GLB-02 top message", () => {
  function Trigger() {
    const { showMessage } = useTopMessage();
    return (
      <>
        <button type="button" onClick={() => showMessage("Saved")}>
          first
        </button>
        <button type="button" onClick={() => showMessage("Booking moved", { label: "View", to: "/bookings/bkg_1" })}>
          second
        </button>
      </>
    );
  }

  it("shows one message in a polite live region for 2 seconds; a new one replaces it", () => {
    vi.useFakeTimers();
    stubFetch({});
    renderScreen(<Trigger />);
    fireEvent.click(screen.getByRole("button", { name: "first" }));
    const region = screen.getByText("Saved").closest("[aria-live]");
    expect(region).toHaveAttribute("aria-live", "polite");

    act(() => {
      vi.advanceTimersByTime(TOP_MESSAGE_MS - 500);
    });
    fireEvent.click(screen.getByRole("button", { name: "second" }));
    expect(screen.queryByText("Saved")).not.toBeInTheDocument();
    expect(screen.getByText("Booking moved")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "View" })).toHaveAttribute("href", "/bookings/bkg_1");

    act(() => {
      vi.advanceTimersByTime(TOP_MESSAGE_MS - 1);
    });
    expect(screen.getByText("Booking moved")).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(screen.queryByText("Booking moved")).not.toBeInTheDocument();
  });
});

describe("GLB-05 update (S03-AC4)", () => {
  it("a waiting service worker shows a dismissible Update available notice", async () => {
    stubFetch({});
    renderApp("/");
    await screen.findByRole("heading", { name: "Book a time without calling" });
    expect(screen.queryByText("Update available")).not.toBeInTheDocument();

    act(() => swHooks?.onWaiting());
    expect(screen.getByText("Update available")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Update" }));
    expect(applyServiceWorkerUpdate).toHaveBeenCalledTimes(1);
  });

  it("the notice can be dismissed", async () => {
    stubFetch({});
    renderApp("/");
    await screen.findByRole("heading", { name: "Book a time without calling" });
    act(() => swHooks?.onWaiting());
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByText("Update available")).not.toBeInTheDocument();
  });

  it("is not shown on a screen with unsaved typed text", () => {
    function DirtyForm() {
      const [value, setValue] = useState("");
      useLeaveConfirmation(value !== "");
      return <Field label="Note" value={value} onChange={(e) => setValue(e.target.value)} />;
    }
    stubFetch({});
    renderScreen(
      <>
        <DirtyForm />
        <UpdateNoticeProbe />
      </>,
    );
    fireEvent.change(screen.getByLabelText("Note"), { target: { value: "Running late" } });
    act(() => swHooks?.onWaiting());
    expect(screen.queryByText("Update available")).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Note"), { target: { value: "" } });
    expect(screen.getByText("Update available")).toBeInTheDocument();
  });

  it("a 426 shows the blocking GLB-05 page whose Update applies the new version", async () => {
    stubFetch({ "/v1/me": () => apiError(426, "CLIENT_VERSION_UNSUPPORTED", "Update.") });
    renderApp("/account");
    fireEvent.click(await screen.findByRole("button", { name: "Update" }));
    expect(applyServiceWorkerUpdate).toHaveBeenCalledTimes(1);
  });
});

import { UpdateNotice } from "../components/UpdateNotice";

function UpdateNoticeProbe() {
  return <UpdateNotice />;
}

describe("leave confirmation (UFS §2.6)", () => {
  it("asks before unloading only while typed text is unsaved", () => {
    function Form() {
      const [value, setValue] = useState("");
      useLeaveConfirmation(value !== "");
      return <Field label="Reason" value={value} onChange={(e) => setValue(e.target.value)} />;
    }
    stubFetch({});
    renderScreen(<Form />);

    const clean = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(clean);
    expect(clean.defaultPrevented).toBe(false);

    fireEvent.change(screen.getByLabelText("Reason"), { target: { value: "Moving house" } });
    const dirty = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(dirty);
    expect(dirty.defaultPrevented).toBe(true);
  });
});

describe("form fields (UFS §2.2)", () => {
  it("shows the error below the field, keeps the input and links them for screen readers", () => {
    render(<Field label="Phone number" defaultValue="0911" error="Enter a full phone number." />);
    const input = screen.getByLabelText("Phone number");
    expect(input).toHaveValue("0911");
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(input).toHaveAccessibleDescription("Enter a full phone number.");
  });
});

describe("GLB-01 app menu", () => {
  async function openMenu() {
    fireEvent.click(await screen.findByRole("button", { name: "Menu" }));
    return screen.getByRole("dialog", { name: "App menu" });
  }

  it("offers guests Home and Sign in only", async () => {
    stubFetch({});
    renderApp("/");
    const menu = await openMenu();
    expect(within(menu).getByRole("link", { name: "Home" })).toBeInTheDocument();
    expect(within(menu).getByRole("link", { name: "Sign in" })).toBeInTheDocument();
    expect(within(menu).queryByRole("link", { name: "My bookings" })).not.toBeInTheDocument();
  });

  it("offers customers their destinations and Register your business", async () => {
    stubFetch({ "/v1/me": () => ok(user()), "/v1/me/memberships": () => ok({ items: [] }) });
    renderApp("/");
    const menu = await openMenu();
    for (const name of ["Home", "My bookings", "Inbox", "Account", "Register your business"]) {
      expect(await within(menu).findByRole("link", { name })).toBeInTheDocument();
    }
    expect(within(menu).getByRole("button", { name: "Sign out" })).toBeInTheDocument();
    expect(within(menu).queryByRole("group", { name: "Area" })).not.toBeInTheDocument();
  });

  it("gives a receptionist the provider destinations without billing or policies", async () => {
    stubFetch({
      "/v1/me": () => ok(user()),
      "/v1/me/memberships": () => ok({ items: [membership("receptionist")] }),
    });
    renderApp("/business/calendar");
    expect(await screen.findByRole("heading", { name: "Calendar" })).toBeInTheDocument();
    const menu = await openMenu();
    const nav = within(menu).getByRole("navigation", { name: "Provider" });
    const names = within(nav)
      .getAllByRole("link")
      .map((link) => link.textContent);
    expect(names).toEqual([
      "Calendar",
      "Requests",
      "Schedules",
      "Services",
      "Failed notifications",
      "Booking link and QR",
      "Inbox",
    ]);
    expect(within(menu).getByRole("group", { name: "Area" })).toBeInTheDocument();
  });

  it("keeps the business around the inbox opened from it", async () => {
    stubFetch({
      "/v1/me": () => ok(user()),
      "/v1/me/memberships": () => ok({ items: [membership("receptionist")] }),
      "/v1/me/notifications": () => ok({ items: [], next_cursor: null }),
    });
    renderApp("/business/calendar");
    await screen.findByRole("heading", { name: "Calendar" });
    fireEvent.click(within(await openMenu()).getByRole("link", { name: /^Inbox/ }));
    expect(await screen.findByRole("heading", { name: "Inbox" })).toBeInTheDocument();
    expect(within(await openMenu()).getByRole("navigation", { name: "Provider" })).toBeInTheDocument();
  });

  it("closes on the browser Back button without navigating", async () => {
    stubFetch({});
    renderApp("/");
    const menu = await openMenu();
    expect(menu).toHaveAttribute("open");
    act(() => {
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    await waitFor(() => expect(menu).not.toHaveAttribute("open"));
    expect(window.location.pathname).toBe("/");
  });

  it("toggles low-bandwidth mode, remembers it on this device and hides images", async () => {
    stubFetch({});
    renderApp("/");
    const menu = await openMenu();
    const toggle = within(menu).getByRole("switch", { name: /Low-bandwidth mode/ });
    expect(toggle).toHaveAttribute("aria-checked", "false");
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-checked", "true");
    expect(document.documentElement).toHaveAttribute("data-low-bandwidth");
    expect(window.localStorage.getItem("schedora.low-bandwidth")).toBe("on");
  });
});

describe("low-bandwidth images (UFS §2.7)", () => {
  it("omits images when on and lazy-loads them when off", () => {
    window.localStorage.setItem("schedora.low-bandwidth", "on");
    stubFetch({});
    const { unmount } = renderScreen(<SmartImage src="/x.jpg" alt="Salon front" placeholder width={80} height={80} />);
    expect(screen.queryByRole("img")).not.toBeInTheDocument();
    expect(screen.getByText("Image hidden in low-bandwidth mode")).toBeInTheDocument();
    unmount();

    window.localStorage.setItem("schedora.low-bandwidth", "off");
    renderScreen(<SmartImage src="/x.jpg" alt="Salon front" />);
    expect(screen.getByRole("img", { name: "Salon front" })).toHaveAttribute("loading", "lazy");
  });

  it("defaults to on when the device asks to save data", () => {
    vi.stubGlobal("navigator", { ...navigator, onLine: true, connection: { saveData: true } });
    stubFetch({});
    renderScreen(<SmartImage src="/x.jpg" alt="Salon front" />);
    expect(screen.queryByRole("img")).not.toBeInTheDocument();
  });
});

describe("GLB-04 incident banner", () => {
  const base: Incident = {
    id: "inc_1",
    reason: "Power cut",
    region: "Bole",
    starts_at: "2026-09-15T06:00:00Z",
    ends_at: "2026-09-15T18:00:00Z",
    updated_at: "2026-09-15T06:00:00Z",
  };

  it("shows the latest incident with the penalty sentence and how many more", () => {
    render(
      <IncidentBanner
        incidents={[base, { ...base, id: "inc_2", reason: "Internet outage", starts_at: "2026-09-15T07:00:00Z" }]}
      />,
    );
    expect(screen.getByText("Internet outage")).toBeInTheDocument();
    expect(screen.getByText(/and 1 more/)).toBeInTheDocument();
    expect(
      screen.getByText("Late cancellations and missed appointments in this period carry no penalty."),
    ).toBeInTheDocument();
  });

  it("stays dismissed on this device until the incident changes", () => {
    const { unmount } = render(<IncidentBanner incidents={[base]} />);
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByText("Power cut")).not.toBeInTheDocument();
    unmount();

    const { unmount: unmount2 } = render(<IncidentBanner incidents={[base]} />);
    expect(screen.queryByText("Power cut")).not.toBeInTheDocument();
    unmount2();

    render(<IncidentBanner incidents={[{ ...base, updated_at: "2026-09-15T12:00:00Z" }]} />);
    expect(screen.getByText("Power cut")).toBeInTheDocument();
  });
});

describe("area guards", () => {
  it("shows GLB-06, not a forbidden page, to customers in the provider area", async () => {
    stubFetch({ "/v1/me": () => ok(user()), "/v1/me/memberships": () => ok({ items: [] }) });
    renderApp("/business/ledger");
    expect(await screen.findByRole("heading", { name: "We couldn't find that page." })).toBeInTheDocument();
  });

  it("shows GLB-06 to non-admins in the admin area", async () => {
    stubFetch({ "/v1/me": () => ok(user()) });
    renderApp("/admin/limits");
    expect(await screen.findByRole("heading", { name: "We couldn't find that page." })).toBeInTheDocument();
  });

  it("lets admins in", async () => {
    stubFetch({ "/v1/me": () => ok(user({ platform_role: "admin" })) });
    renderApp("/admin/limits");
    expect(await screen.findByRole("heading", { name: "Platform limits" })).toBeInTheDocument();
  });

  it("sends guests to sign in", async () => {
    stubFetch({});
    renderApp("/business/calendar");
    await screen.findByRole("heading", { name: "Sign in" });
    expect(new URLSearchParams(window.location.search).get("return_to")).toBe("/business/calendar");
  });

  it("returns to the Customer area when the remembered business is gone", async () => {
    window.localStorage.setItem("schedora.selected-provider", "prv_gone");
    stubFetch({
      "/v1/me": () => ok(user()),
      "/v1/me/memberships": () => ok({ items: [membership("owner", "Abel Barber", "prv_2")] }),
    });
    renderApp("/business/calendar");
    expect(await screen.findByText("You no longer have access to that business")).toBeInTheDocument();
    expect(window.location.pathname).toBe("/");
  });
});

describe("area guard read failures", () => {
  it("shows GLB-07, not GLB-06, when the business list fails to load", async () => {
    stubFetch({
      "/v1/me": () => ok(user()),
      "/v1/me/memberships": () => apiError(500, "INTERNAL_ERROR", "internal server error", { "X-Request-ID": "req-9" }),
    });
    renderApp("/business/calendar");
    expect(await screen.findByRole("heading", { name: "Something went wrong on our side." })).toBeInTheDocument();
    expect(screen.getByText("req-9")).toBeInTheDocument();
  });
});
