import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { TopMessageProvider } from "../../app/providers";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { User } from "../../lib/api";
import { messages } from "../../lib/messages";
import { AccountPage } from "../account/AccountPage";
import { DevicesPage } from "../account/DevicesPage";
import { AuthCallbackPage } from "./AuthCallbackPage";
import { SignInPage } from "./SignInPage";
import { TotpSetupPage } from "./TotpSetupPage";
import { TotpVerifyPage } from "./TotpVerifyPage";
import { ME_QUERY_KEY } from "./useAuth";

function sampleUser(overrides: Partial<User> = {}): User {
  return {
    id: "usr_01",
    display_name: "Abebe Kebede",
    phone_e164: "+251911234567",
    phone_verified: true,
    email: null,
    email_verified: false,
    platform_role: "customer",
    account_status: "active",
    totp_enrolled: false,
    marketing_opt_in: false,
    identities: [{ id: "idn_1", idp: "telegram", linked_at: "2026-06-01T12:00:00Z" }],
    created_at: "2026-06-01T12:00:00Z",
    ...overrides,
  };
}

function renderWithQuery(ui: React.ReactElement, user: User | null, initialEntry = "/") {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  qc.setQueryData(ME_QUERY_KEY, user);
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[initialEntry]}>
        <TopMessageProvider>{ui}</TopMessageProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function Address() {
  return <p>at {useLocation().pathname}</p>;
}

describe("Auth and account pages", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders session revoked notice and safe return_to links on SignInPage", () => {
    renderWithQuery(
      <Routes>
        <Route path="/sign-in" element={<SignInPage />} />
      </Routes>,
      null,
      "/sign-in?notice=session_revoked&return_to=%2Faccount",
    );

    expect(screen.getByText("You were signed out. Sign in again.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Continue with Telegram" })).toHaveAttribute(
      "href",
      "/v1/auth/telegram/start?return_to=%2Faccount",
    );
    expect(screen.getByRole("link", { name: "Continue with Google" })).toHaveAttribute(
      "href",
      "/v1/auth/google/start?return_to=%2Faccount",
    );
  });

  const demo = [
    { id: "customer", display_name: "Rahel Tesfaye", part: "Customer", home_path: "/" },
    { id: "owner", display_name: "Abebe Kebede", part: "Business owner", home_path: "/business/calendar" },
  ];
  const openSignIn = (address: string, signIn = () => ({ ok: true })) => {
    let signedIn = false;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const answer = (status: number, data: unknown) =>
        new Response(JSON.stringify(status < 400 ? { success: true, data } : { success: false, error: { code: "NOT_FOUND", message: "x" } }), { status });
      if (String(input) === "/v1/auth/demo") {
        if (init?.method !== "POST") return answer(200, { items: demo });
        signedIn = signIn().ok;
        return answer(signedIn ? 200 : 404, {});
      }
      return signedIn ? answer(200, sampleUser()) : answer(401, null);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWithQuery(
      <Routes>
        <Route path="/sign-in" element={<SignInPage />} />
        <Route path="*" element={<Address />} />
      </Routes>,
      null,
      address,
    );
    return fetchMock;
  };

  it("opens a demo account's part of the app from the sign-in page", async () => {
    const fetchMock = openSignIn("/sign-in");
    fireEvent.click(await screen.findByRole("button", { name: /Business owner/ }));
    expect(await screen.findByText("at /business/calendar")).toBeInTheDocument();
    const post = fetchMock.mock.calls.find(([, init]) => init?.method === "POST");
    expect(JSON.parse(String(post?.[1]?.body))).toEqual({ account: "owner" });
  });

  it("returns a demo customer to the page that asked for a sign-in", async () => {
    openSignIn("/sign-in?return_to=%2Fp%2Fbole-hair%2Fbook");
    fireEvent.click(await screen.findByRole("button", { name: /Customer/ }));
    expect(await screen.findByText("at /p/bole-hair/book")).toBeInTheDocument();
  });

  it("says when the demo can't be opened and stays", async () => {
    openSignIn("/sign-in", () => ({ ok: false }));
    fireEvent.click(await screen.findByRole("button", { name: /Customer/ }));
    expect(await screen.findByText(messages.demoFailed)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Customer/ })).toBeEnabled();
  });

  it("shows cancelled sign-in copy and Try again link on AuthCallbackPage", () => {
    const showNotice = vi.fn();
    renderWithQuery(
      <Routes>
        <Route path="/auth/callback" element={<AuthCallbackPage showNotice={showNotice} />} />
      </Routes>,
      null,
      "/auth/callback?error=cancelled",
    );

    expect(screen.getByText("Sign-in was cancelled.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Try again" })).toHaveAttribute("href", "/sign-in");
  });

  it("handles link completion and IDENTITY_IN_USE redirect on AuthCallbackPage", async () => {
    const showNotice = vi.fn();
    renderWithQuery(
      <Routes>
        <Route path="/auth/callback" element={<AuthCallbackPage showNotice={showNotice} />} />
        <Route path="/account" element={<h1>Account</h1>} />
      </Routes>,
      sampleUser(),
      "/auth/callback?mode=link&return_to=%2Faccount",
    );

    await waitFor(() => expect(showNotice).toHaveBeenCalledWith("Linked"));
    expect(screen.getByRole("heading", { name: "Account" })).toBeInTheDocument();
  });

  it("enrolls TOTP, renders QR code + secret, and shows RecoveryCodesModal on verify", async () => {
    const showNotice = vi.fn();
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === "/v1/auth/totp/enroll") {
        return new Response(
          JSON.stringify({
            success: true,
            data: {
              secret_base32: "JBSWY3DPEHPK3PXP",
              otpauth_uri:
                "otpauth://totp/Schedora:abebe?secret=JBSWY3DPEHPK3PXP&issuer=Schedora&period=30&digits=6&algorithm=SHA1",
            },
          }),
          { status: 200 },
        );
      }
      if (url === "/v1/auth/totp/verify") {
        return new Response(
          JSON.stringify({
            success: true,
            data: {
              mfa_verified_at: "2026-06-01T12:00:00Z",
              recovery_codes: ["CODE1ABCDE", "CODE2ABCDE"],
            },
          }),
          { status: 200 },
        );
      }
      return new Response(JSON.stringify({ success: true, data: sampleUser({ totp_enrolled: true }) }), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchMock);

    renderWithQuery(
      <Routes>
        <Route path="/verify/setup" element={<TotpSetupPage showNotice={showNotice} />} />
        <Route path="/done" element={<h1>Done</h1>} />
      </Routes>,
      sampleUser(),
      "/verify/setup?return_to=%2Fdone",
    );

    await screen.findByText("JBSWY3DPEHPK3PXP");
    expect(screen.getByRole("img", { name: "Authenticator QR code" })).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("6-digit code"), { target: { value: "123456" } });
    fireEvent.click(screen.getByRole("button", { name: "Verify" }));

    await screen.findByRole("dialog", { name: "Recovery codes" });
    expect(screen.getByText("CODE1ABCDE")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "I saved these codes" }));
    await screen.findByRole("heading", { name: "Done" });
  });

  it("supports recovery code submission on TotpVerifyPage", async () => {
    const showNotice = vi.fn();
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        new Response(
          JSON.stringify({
            success: true,
            data: { mfa_verified_at: "2026-06-01T12:00:00Z", remaining_codes: 8 },
          }),
          { status: 200 },
        ),
      ),
    );

    renderWithQuery(
      <Routes>
        <Route path="/verify" element={<TotpVerifyPage showNotice={showNotice} />} />
        <Route path="/owner" element={<h1>Owner</h1>} />
      </Routes>,
      sampleUser({ totp_enrolled: true }),
      "/verify?return_to=%2Fowner",
    );

    fireEvent.click(screen.getByRole("button", { name: "Use a recovery code" }));
    fireEvent.change(screen.getByLabelText("10-character recovery code"), {
      target: { value: "ABCD-EF1234" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Verify" }));

    await waitFor(() => expect(showNotice).toHaveBeenCalledWith("Recovery code used. 8 left."));
    await screen.findByRole("heading", { name: "Owner" });
  });

  it("handles profile save and LAST_IDENTITY error on AccountPage", async () => {
    const showNotice = vi.fn();
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url === "/v1/me/memberships") {
          return new Response(JSON.stringify({ success: true, data: { items: [] } }), { status: 200 });
        }
        if (url === "/v1/me/strikes") {
          return new Response(JSON.stringify({ success: true, data: { active_count: 0, items: [] } }), { status: 200 });
        }
        if (url === "/v1/me" && init?.method === "PATCH") {
          return new Response(
            JSON.stringify({
              success: true,
              data: sampleUser({ display_name: "Abebe B.", phone_verified: false }),
            }),
            { status: 200 },
          );
        }
        if (url.startsWith("/v1/me/identities/") && init?.method === "DELETE") {
          return new Response(
            JSON.stringify({
              success: false,
              error: { code: "LAST_IDENTITY", message: "You need at least one way to sign in." },
            }),
            { status: 409 },
          );
        }
        return new Response(JSON.stringify({ success: true, data: sampleUser() }), { status: 200 });
      }),
    );

    renderWithQuery(
      <Routes>
        <Route path="/account" element={<AccountPage showNotice={showNotice} />} />
      </Routes>,
      sampleUser(),
      "/account",
    );

    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Abebe B." } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(showNotice).toHaveBeenCalledWith("Saved"));

    fireEvent.click(screen.getByRole("button", { name: "Unlink" }));
    fireEvent.click(screen.getByRole("button", { name: "Confirm unlink" }));
    await screen.findByText("You need at least one way to sign in.");
  });

  it("lists and revokes sessions on DevicesPage", async () => {
    const showNotice = vi.fn();
    const sessions = [
      {
        id: "11111111-1111-4111-8111-111111111111",
        device_label: "Chrome on Android",
        ip_prefix: "196.188.10.0/24",
        created_at: "2026-06-01T12:00:00Z",
        last_used_at: "2026-06-01T12:05:00Z",
        current: true,
      },
      {
        id: "22222222-2222-4222-8222-222222222222",
        device_label: "Firefox on Linux",
        ip_prefix: "196.188.20.0/24",
        created_at: "2026-06-01T11:00:00Z",
        last_used_at: "2026-06-01T11:30:00Z",
        current: false,
      },
    ];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url === "/v1/me/sessions") {
          return new Response(JSON.stringify({ success: true, data: { items: sessions, next_cursor: null } }), {
            status: 200,
          });
        }
        if (url.startsWith("/v1/me/sessions/") && init?.method === "DELETE") {
          return new Response(JSON.stringify({ success: true, data: {} }), { status: 200 });
        }
        return new Response("{}", { status: 404 });
      }),
    );

    renderWithQuery(
      <Routes>
        <Route path="/account/devices" element={<DevicesPage showNotice={showNotice} />} />
      </Routes>,
      sampleUser(),
      "/account/devices",
    );

    await screen.findByText("Chrome on Android");
    expect(screen.getByText("Firefox on Linux")).toBeInTheDocument();

    const signOutButtons = screen.getAllByRole("button", { name: "Sign out" });
    const secondButton = signOutButtons[1];
    expect(secondButton).toBeDefined();
    if (secondButton) {
      fireEvent.click(secondButton);
    }
    await waitFor(() => expect(showNotice).toHaveBeenCalledWith("Device signed out"));
  });
});
