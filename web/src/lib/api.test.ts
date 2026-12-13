import { afterEach, describe, expect, it, vi } from "vitest";

import { ApiError, apiRequest, registerAuthHandlers } from "./api";

describe("apiRequest auth handling", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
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
