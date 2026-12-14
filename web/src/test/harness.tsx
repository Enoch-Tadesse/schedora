import type { ReactElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { vi } from "vitest";

import { App } from "../App";
import { AppProviders } from "../app/providers";

export type FetchHandler = (init: RequestInit | undefined, url: string) => Response | Promise<Response>;

export function json(status: number, body: unknown, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });
}

export function apiError(status: number, code: string, message: string, headers: Record<string, string> = {}) {
  return json(status, { success: false, error: { code, message } }, headers);
}

export function ok(data: unknown): Response {
  return json(200, { success: true, data });
}

const guestDefaults: Record<string, FetchHandler> = {
  "/v1/me": () => apiError(401, "UNAUTHENTICATED", "Sign in."),
  "/v1/auth/refresh": () => apiError(401, "UNAUTHENTICATED", "Sign in."),
};

/** Stubs fetch with handlers keyed by path (query string ignored); unknown paths answer 404. */
export function stubFetch(handlers: Record<string, FetchHandler>) {
  const all = { ...guestDefaults, ...handlers };
  const mock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const handler = all[url.split("?")[0] ?? url];
    if (!handler) {
      return apiError(404, "NOT_FOUND", "Not found.");
    }
    return handler(init, url);
  });
  vi.stubGlobal("fetch", mock);
  return mock;
}

export function testQueryClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 0 }, mutations: { retry: false } } });
}

/** Renders the whole app at an address. */
export function renderApp(path = "/", queryClient = testQueryClient()) {
  window.history.replaceState(null, "", path);
  return { queryClient, ...render(<App queryClient={queryClient} />) };
}

/** Renders one screen inside the global providers, without the shell. */
export function renderScreen(ui: ReactElement, path = "/", queryClient = testQueryClient()) {
  return {
    queryClient,
    ...render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={[path]}>
          <AppProviders>
            <Routes>
              <Route path="*" element={ui} />
            </Routes>
          </AppProviders>
        </MemoryRouter>
      </QueryClientProvider>,
    ),
  };
}
