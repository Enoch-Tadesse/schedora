// S03-AC1: component tests for each outcome in UFS §2.3, with a mocked client.

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ActionError } from "../components/ActionError";
import { Button } from "../components/Button";
import { QueryView } from "../components/QueryView";
import { useIdempotentAction } from "../hooks/useIdempotentAction";
import { apiRequest } from "../lib/api";
import { apiError, ok, renderApp, renderScreen, stubFetch } from "../test/harness";

vi.mock("../sw/register", () => ({
  registerServiceWorker: vi.fn(),
  applyServiceWorkerUpdate: vi.fn(),
}));

function ThingPage() {
  const query = useQuery({ queryKey: ["thing"], queryFn: () => apiRequest<{ name: string }>("/v1/thing") });
  return <QueryView query={query}>{(thing) => <h1>{thing.name}</h1>}</QueryView>;
}

function SaveAction() {
  const queryClient = useQueryClient();
  const save = useIdempotentAction((key: string) =>
    apiRequest("/v1/thing", { method: "POST", body: { name: "x" }, idempotencyKey: key }),
  );
  return (
    <div>
      <ActionError
        failure={save.failure}
        retryIn={save.retryIn}
        onRefresh={() => void queryClient.invalidateQueries()}
      />
      <Button onClick={() => void save.run()} disabled={!save.canRun} loading={save.pending}>
        Save
      </Button>
    </div>
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("401 outcomes", () => {
  it("UNAUTHENTICATED refreshes once, then sends the user to sign in with a return address", async () => {
    const fetchMock = stubFetch({
      "/v1/me": () => apiError(401, "UNAUTHENTICATED", "Sign in."),
      "/v1/auth/refresh": () => apiError(401, "UNAUTHENTICATED", "Sign in."),
    });
    renderApp("/account/devices");
    await screen.findByRole("heading", { name: "Sign in" });
    expect(window.location.pathname).toBe("/sign-in");
    expect(new URLSearchParams(window.location.search).get("return_to")).toBe("/account/devices");
    expect(fetchMock.mock.calls.some(([url]) => String(url) === "/v1/auth/refresh")).toBe(true);
  });

  it("SESSION_REVOKED signs the user out with a message", async () => {
    stubFetch({
      "/v1/me": () => apiError(401, "UNAUTHENTICATED", "Sign in."),
      "/v1/auth/refresh": () => apiError(401, "SESSION_REVOKED", "Revoked."),
    });
    renderApp("/account/devices");
    expect(await screen.findByText("You were signed out. Sign in again.")).toBeInTheDocument();
    expect(window.location.pathname).toBe("/sign-in");
  });

  it("MFA_REQUIRED sends an enrolled user to the code page and back", async () => {
    stubFetch({
      "/v1/me": () => json401Mfa(true),
    });
    renderApp("/account/devices");
    await waitFor(() => expect(window.location.pathname).toBe("/verify"));
    expect(new URLSearchParams(window.location.search).get("return_to")).toBe("/account/devices");
  });

  it.each(["MFA_REQUIRED", "UNAUTHENTICATED"])("several %s answers for one page keep its address to return to", async (code) => {
    const refuse = () => apiError(401, code, "No.");
    stubFetch({ "/v1/first": refuse, "/v1/second": refuse, "/v1/auth/refresh": () => apiError(401, "UNAUTHENTICATED", "No.") });
    renderApp("/no/such/place?tab=2");
    await screen.findByRole("heading", { name: "We couldn't find that page." });
    await expect(apiRequest("/v1/first")).rejects.toThrow();
    await waitFor(() => expect(window.location.pathname).not.toBe("/no/such/place"));
    await expect(apiRequest("/v1/second")).rejects.toThrow();
    await waitFor(() => expect(new URLSearchParams(window.location.search).get("return_to")).toBe("/no/such/place?tab=2"));
  });
});

function json401Mfa(enrolled: boolean) {
  return new Response(
    JSON.stringify({ success: false, error: { code: "MFA_REQUIRED", message: "Verify.", details: { enrolled } } }),
    { status: 401 },
  );
}

describe("404 outcomes", () => {
  it("a page read shows GLB-06", async () => {
    stubFetch({ "/v1/thing": () => apiError(404, "NOT_FOUND", "Not found.") });
    renderScreen(<ThingPage />);
    expect(await screen.findByRole("heading", { name: "We couldn't find that page." })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go home" })).toHaveAttribute("href", "/");
  });

  it("an action says the item is gone and offers a refresh", async () => {
    stubFetch({ "/v1/thing": () => apiError(404, "NOT_FOUND", "Not found.") });
    renderScreen(<SaveAction />);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("This item is no longer available");
    expect(screen.getByRole("button", { name: "Refresh" })).toBeInTheDocument();
  });

  it("an unknown address shows GLB-06 inside the shell", async () => {
    stubFetch({});
    renderApp("/no/such/place");
    expect(await screen.findByRole("heading", { name: "We couldn't find that page." })).toBeInTheDocument();
  });
});

describe("426 CLIENT_VERSION_UNSUPPORTED", () => {
  it("replaces the page with GLB-05", async () => {
    stubFetch({ "/v1/me": () => apiError(426, "CLIENT_VERSION_UNSUPPORTED", "Update.") });
    renderApp("/");
    expect(await screen.findByRole("heading", { name: "A new version of Schedora is available." })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Update" })).toBeInTheDocument();
  });
});

describe("429 RATE_LIMITED", () => {
  it("shows the wait from Retry-After and keeps the action disabled until then", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    stubFetch({ "/v1/thing": () => apiError(429, "RATE_LIMITED", "Slow down.", { "Retry-After": "3" }) });
    renderScreen(<SaveAction />);
    const button = screen.getByRole("button", { name: "Save" });
    fireEvent.click(button);
    expect(await screen.findByRole("alert")).toHaveTextContent("Too many attempts. Try again in 3 seconds.");
    expect(button).toBeDisabled();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(screen.getByRole("alert")).toHaveTextContent("Try again in 2 seconds.");

    await act(async () => {
      await vi.advanceTimersByTimeAsync(2500);
    });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(button).toBeEnabled();
  });
});

describe("5xx outcomes", () => {
  it("a read shows GLB-07 with the request ID, and Retry loads the page", async () => {
    let calls = 0;
    stubFetch({
      "/v1/thing": () => {
        calls += 1;
        return calls === 1
          ? apiError(500, "INTERNAL_ERROR", "internal server error", { "X-Request-ID": "req-abc" })
          : ok({ name: "Haircut" });
      },
    });
    renderScreen(<ThingPage />);
    expect(await screen.findByRole("heading", { name: "Something went wrong on our side." })).toBeInTheDocument();
    expect(screen.getByText("req-abc")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("heading", { name: "Haircut" })).toBeInTheDocument();
  });

  it("a write shows the inline check-before-retrying message", async () => {
    stubFetch({ "/v1/thing": () => apiError(500, "INTERNAL_ERROR", "internal server error") });
    renderScreen(<SaveAction />);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong. Check before trying again.");
  });

  it("a retried write reuses the same Idempotency-Key", async () => {
    const keys: string[] = [];
    let calls = 0;
    stubFetch({
      "/v1/thing": (init) => {
        keys.push(new Headers(init?.headers).get("Idempotency-Key") ?? "");
        calls += 1;
        return calls === 1 ? apiError(502, "INTERNAL_ERROR", "internal server error") : ok({});
      },
    });
    renderScreen(<SaveAction />);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByRole("alert");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
    expect(keys).toHaveLength(2);
    expect(keys[0]).toBeTruthy();
    expect(keys[1]).toBe(keys[0]);
  });
});

describe("503 and network loss", () => {
  it("503 shows GLB-03 and disables writes", async () => {
    stubFetch({ "/v1/thing": () => apiError(503, "SERVICE_UNAVAILABLE", "Down.") });
    renderScreen(
      <>
        <OfflineProbe />
        <ThingPage />
        <SaveAction />
      </>,
    );
    expect(
      await screen.findByText("You're offline. Showing the last loaded information. Changes are turned off."),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("opened without a network, it asks again at once when the network returns", async () => {
    let up = false;
    const onLine = vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    stubFetch({ "/v1/thing": () => (up ? ok({ name: "Loaded" }) : Promise.reject(new TypeError("Failed to fetch"))) });
    renderScreen(
      <>
        <OfflineProbe />
        <ThingPage />
      </>,
    );
    expect(await screen.findByText(/You're offline/)).toBeInTheDocument();
    up = true;
    onLine.mockRestore();
    act(() => void window.dispatchEvent(new Event("online")));
    await waitFor(() => expect(screen.queryByText(/You're offline/)).not.toBeInTheDocument());
  });

  it("losing the network shows GLB-03 and reconnecting hides it", async () => {
    stubFetch({});
    renderApp("/");
    await screen.findByRole("heading", { name: "Book a time without calling" });
    act(() => {
      window.dispatchEvent(new Event("offline"));
    });
    expect(
      screen.getByText("You're offline. Showing the last loaded information. Changes are turned off."),
    ).toBeInTheDocument();
    act(() => {
      window.dispatchEvent(new Event("online"));
    });
    expect(screen.queryByText(/You're offline/)).not.toBeInTheDocument();
  });
});

import { OfflineBanner } from "../components/OfflineBanner";

function OfflineProbe() {
  return <OfflineBanner />;
}
