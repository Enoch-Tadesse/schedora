import { afterEach, describe, expect, it, vi } from "vitest";

import {
  ApiError,
  apiRequest,
  NetworkError,
  registerAuthHandlers,
  subscribeApiEvents,
  WRITE_TIMEOUT_MS,
  type ApiEvent,
} from "./api";

describe("apiRequest auth handling", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it.each([
    ["the network", () => Promise.reject(new TypeError("Failed to fetch")), (e: unknown) => e instanceof NetworkError && e.reason === "offline"],
    ["a server error", async () => new Response("{}", { status: 503 }), (e: unknown) => e instanceof ApiError && e.status === 503],
  ])("is not signed out when %s stops the session from being renewed", async (_, refresh, expected) => {
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) =>
      String(input) === "/v1/auth/refresh"
        ? refresh()
        : new Response(JSON.stringify({ success: false, error: { code: "UNAUTHENTICATED", message: "Sign in." } }), { status: 401 })));
    const onUnauthenticated = vi.fn();
    const stop = registerAuthHandlers({ onSessionRevoked: vi.fn(), onUnauthenticated, onMFARequired: vi.fn() });
    const error: unknown = await apiRequest("/v1/me").catch((e: unknown) => e);
    stop();
    expect(expected(error)).toBe(true);
    expect(onUnauthenticated).not.toHaveBeenCalled();
  });

  it("deduplicates concurrent 401 refreshes and retries once with required headers", async () => {
    let callsToMe = 0;
    let refreshCalls = 0;

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const headers = new Headers(init?.headers);
      expect(headers.get("X-Schedora-Client")).toBe("web");
      expect(headers.get("X-App-Version")).toBe("1.0.0");
      expect(headers.get("X-Request-ID")).toBeTruthy();
      expect(init?.credentials).toBe("include");

      if (url === "/v1/auth/refresh") {
        refreshCalls++;
        return new Response(JSON.stringify({ success: true, data: { expires_at: "2026-06-01T12:10:00Z" } }), {
          status: 200,
        });
      }
      if (url === "/v1/me") {
        callsToMe++;
        if (callsToMe <= 2) {
          return new Response(
            JSON.stringify({ success: false, error: { code: "UNAUTHENTICATED", message: "Sign in." } }),
            { status: 401 },
          );
        }
        return new Response(JSON.stringify({ success: true, data: { id: "usr_1", display_name: "Abebe" } }), {
          status: 200,
        });
      }
      return new Response("{}", { status: 404 });
    });

    vi.stubGlobal("fetch", fetchMock);

    const [a, b] = await Promise.all([
      apiRequest<{ id: string }>("/v1/me"),
      apiRequest<{ id: string }>("/v1/me"),
    ]);

    expect(a.id).toBe("usr_1");
    expect(b.id).toBe("usr_1");
    expect(refreshCalls).toBe(1);
    expect(callsToMe).toBe(4);
  });

  it("routes SESSION_REVOKED and MFA_REQUIRED through registered handlers", async () => {
    const onSessionRevoked = vi.fn();
    const onUnauthenticated = vi.fn();
    const onMFARequired = vi.fn();
    const unregister = registerAuthHandlers({ onSessionRevoked, onUnauthenticated, onMFARequired });

    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === "/v1/revoked") {
        return new Response(
          JSON.stringify({ success: false, error: { code: "SESSION_REVOKED", message: "revoked" } }),
          { status: 401 },
        );
      }
      if (url === "/v1/mfa-setup") {
        return new Response(
          JSON.stringify({
            success: false,
            error: { code: "MFA_REQUIRED", message: "mfa", details: { enrolled: false } },
          }),
          { status: 401 },
        );
      }
      return new Response(
        JSON.stringify({
          success: false,
          error: { code: "MFA_REQUIRED", message: "mfa", details: { enrolled: true } },
        }),
        { status: 401 },
      );
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(apiRequest("/v1/revoked")).rejects.toBeInstanceOf(ApiError);
    expect(onSessionRevoked).toHaveBeenCalledTimes(1);

    await expect(apiRequest("/v1/mfa-setup", { returnTo: "/owner" })).rejects.toBeInstanceOf(ApiError);
    expect(onMFARequired).toHaveBeenCalledWith(false, "/owner");

    await expect(apiRequest("/v1/mfa-verify", { returnTo: "/admin" })).rejects.toBeInstanceOf(ApiError);
    expect(onMFARequired).toHaveBeenCalledWith(true, "/admin");

    unregister();
  });
});

describe("apiRequest shared outcomes", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  it("sends the Idempotency-Key it is given and the app version", async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      const headers = new Headers(init?.headers);
      expect(headers.get("Idempotency-Key")).toBe("key-123");
      expect(headers.get("X-App-Version")).toBe("1.0.0");
      return new Response(JSON.stringify({ success: true, data: { ok: true } }), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchMock);
    await expect(
      apiRequest("/v1/things", { method: "POST", body: {}, idempotencyKey: "key-123" }),
    ).resolves.toEqual({ ok: true });
  });

  it("gives up on a write after 15 seconds with a timeout error", async () => {
    vi.useFakeTimers();
    vi.stubGlobal(
      "fetch",
      vi.fn(
        (_input: RequestInfo | URL, init?: RequestInit) =>
          new Promise<Response>((_resolve, reject) => {
            init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
          }),
      ),
    );
    const pending = apiRequest("/v1/things", { method: "POST", body: {} });
    const assertion = expect(pending).rejects.toMatchObject({ name: "NetworkError", reason: "timeout" });
    await vi.advanceTimersByTimeAsync(WRITE_TIMEOUT_MS - 1);
    await vi.advanceTimersByTimeAsync(1);
    await assertion;
  });

  it("refuses writes while the browser is offline without sending them", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    vi.stubGlobal("navigator", { ...navigator, onLine: false });
    await expect(apiRequest("/v1/things", { method: "POST", body: {} })).rejects.toBeInstanceOf(NetworkError);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("reports 426, 503, network loss and recovery to the shell", async () => {
    const events: ApiEvent[] = [];
    const unsubscribe = subscribeApiEvents((event) => events.push(event));
    const responses: Array<() => Promise<Response>> = [
      async () =>
        new Response(
          JSON.stringify({ success: false, error: { code: "CLIENT_VERSION_UNSUPPORTED", message: "Update" } }),
          { status: 426 },
        ),
      async () =>
        new Response(JSON.stringify({ success: false, error: { code: "SERVICE_UNAVAILABLE", message: "Down" } }), {
          status: 503,
        }),
      async () => {
        throw new TypeError("Failed to fetch");
      },
      async () => new Response(JSON.stringify({ success: true, data: {} }), { status: 200 }),
    ];
    vi.stubGlobal(
      "fetch",
      vi.fn(() => (responses.shift() ?? (() => Promise.reject(new Error("unexpected"))))()),
    );

    await expect(apiRequest("/v1/a")).rejects.toMatchObject({ status: 426 });
    await expect(apiRequest("/v1/b")).rejects.toMatchObject({ status: 503 });
    await expect(apiRequest("/v1/c")).rejects.toMatchObject({ name: "NetworkError", reason: "offline" });
    await apiRequest("/v1/d");
    unsubscribe();

    expect(events).toEqual([
      { type: "reachable" },
      { type: "client-outdated" },
      { type: "unreachable", cause: "service-unavailable" },
      { type: "unreachable", cause: "network" },
      { type: "reachable" },
    ]);
  });

  it("puts the request ID on errors for GLB-07", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(JSON.stringify({ success: false, error: { code: "INTERNAL_ERROR", message: "internal server error" } }), {
            status: 500,
            headers: { "X-Request-ID": "req-from-server" },
          }),
      ),
    );
    await expect(apiRequest("/v1/x")).rejects.toMatchObject({ status: 500, requestId: "req-from-server" });
  });
});
