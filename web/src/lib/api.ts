import type { components } from "../api/schema";
import { APP_VERSION } from "./version";

export type ErrorCode = components["schemas"]["ErrorCode"];
export type ErrorEnvelope = components["schemas"]["ErrorEnvelope"];
export type User = components["schemas"]["User"];
export type DemoAccount = components["schemas"]["DemoAccount"];
export type Session = components["schemas"]["Session"];
export type SessionsPageData = components["schemas"]["SessionsPageData"];
export type Membership = components["schemas"]["Membership"];
export type TOTPEnrollData = components["schemas"]["TOTPEnrollData"];
export type TOTPVerifyData = components["schemas"]["TOTPVerifyData"];
export type TOTPRecoverData = components["schemas"]["TOTPRecoverData"];
export type RecoveryCodesData = components["schemas"]["RecoveryCodesData"];
export type RefreshData = components["schemas"]["RefreshData"];
export type UpdateMeRequest = components["schemas"]["UpdateMeRequest"];

export class ApiError extends Error {
  readonly status: number;
  readonly code: ErrorCode;
  readonly details?: Record<string, unknown>;
  readonly retryAfterSeconds?: number;
  requestId?: string;

  constructor(
    status: number,
    code: ErrorCode,
    message: string,
    details?: Record<string, unknown>,
    retryAfterSeconds?: number,
    requestId?: string,
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.details = details;
    this.retryAfterSeconds = retryAfterSeconds;
    this.requestId = requestId;
  }
}

/** The request never got an HTTP response: no network, a timeout, or a write blocked while offline. */
export class NetworkError extends Error {
  readonly reason: "offline" | "timeout";
  readonly requestId?: string;

  constructor(reason: "offline" | "timeout", requestId?: string) {
    super(reason === "timeout" ? "The request timed out." : "The network is unreachable.");
    this.name = "NetworkError";
    this.reason = reason;
    this.requestId = requestId;
  }
}

/** Writes give up after 15 seconds (UFS §2.4, AC-013). */
export const WRITE_TIMEOUT_MS = 15_000;

export type ApiEvent =
  | { type: "reachable" }
  | { type: "unreachable"; cause: "network" | "service-unavailable" }
  | { type: "client-outdated" };

type ApiEventListener = (event: ApiEvent) => void;
const apiListeners = new Set<ApiEventListener>();

/** Lets the shell react to outcomes every screen shares (offline banner, GLB-05). */
export function subscribeApiEvents(listener: ApiEventListener): () => void {
  apiListeners.add(listener);
  return () => {
    apiListeners.delete(listener);
  };
}

function emit(event: ApiEvent) {
  for (const listener of apiListeners) {
    listener(event);
  }
}

function observe(res: Response) {
  if (res.status === 503) {
    emit({ type: "unreachable", cause: "service-unavailable" });
    return;
  }
  emit({ type: "reachable" });
  if (res.status === 426) {
    emit({ type: "client-outdated" });
  }
}

export interface AuthHandlers {
  onSessionRevoked: () => void;
  onUnauthenticated: (returnTo: string) => void;
  onMFARequired: (enrolled: boolean, returnTo: string) => void;
}

const defaultHandlers: AuthHandlers = {
  onSessionRevoked: () => {
    window.location.assign("/sign-in?notice=session_revoked");
  },
  onUnauthenticated: (returnTo: string) => {
    window.location.assign(`/sign-in?return_to=${encodeURIComponent(returnTo)}`);
  },
  onMFARequired: (enrolled: boolean, returnTo: string) => {
    const base = enrolled ? "/verify" : "/verify/setup";
    window.location.assign(`${base}?return_to=${encodeURIComponent(returnTo)}`);
  },
};

let authHandlers: AuthHandlers = defaultHandlers;

export function registerAuthHandlers(handlers: AuthHandlers): () => void {
  authHandlers = handlers;
  return () => {
    authHandlers = defaultHandlers;
  };
}

let refreshPromise: Promise<RefreshResult> | null = null;

type RefreshResult =
  | { ok: true }
  /** cause: the server could not be asked, so the session may well be alive. */
  | { ok: false; sessionRevoked: boolean; cause?: ApiError | NetworkError };

function newRequestID(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `req-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

function parseRetryAfter(res: Response): number | undefined {
  const raw = res.headers.get("Retry-After");
  if (!raw) {
    return undefined;
  }
  const n = Number(raw);
  return Number.isFinite(n) && n > 0 ? Math.ceil(n) : undefined;
}

async function parseError(res: Response, requestId?: string): Promise<ApiError> {
  const err = await parseErrorBody(res);
  err.requestId = res.headers.get("X-Request-ID") ?? requestId;
  return err;
}

async function parseErrorBody(res: Response): Promise<ApiError> {
  const retryAfter = parseRetryAfter(res);
  try {
    const body = (await res.json()) as Partial<ErrorEnvelope>;
    if (body && body.success === false && body.error) {
      return new ApiError(
        res.status,
        body.error.code,
        body.error.message,
        body.error.details,
        retryAfter,
      );
    }
  } catch {
    // Non-JSON error response falls through to generic error below.
  }
  const fallbackCode: ErrorCode =
    res.status === 401
      ? "UNAUTHENTICATED"
      : res.status === 429
        ? "RATE_LIMITED"
        : res.status === 503
          ? "SERVICE_UNAVAILABLE"
          : "INTERNAL_ERROR";
  return new ApiError(res.status, fallbackCode, res.statusText || "Request failed.", undefined, retryAfter);
}

async function runSingleFlightRefresh(): Promise<RefreshResult> {
  if (!refreshPromise) {
    refreshPromise = (async () => {
      try {
        const res = await fetch("/v1/auth/refresh", {
          method: "POST",
          credentials: "include",
          headers: {
            "X-Schedora-Client": "web",
            "X-App-Version": APP_VERSION,
            "X-Request-ID": newRequestID(),
          },
        });
        observe(res);
        if (res.ok) {
          return { ok: true };
        }
        const err = await parseError(res);
        return {
          ok: false,
          sessionRevoked: err.code === "SESSION_REVOKED",
          cause: res.status === 401 ? undefined : err,
        };
      } catch {
        emit({ type: "unreachable", cause: "network" });
        return { ok: false, sessionRevoked: false, cause: new NetworkError("offline", newRequestID()) };
      } finally {
        refreshPromise = null;
      }
    })();
  }
  return refreshPromise;
}

export interface RequestOptions {
  method?: "GET" | "POST" | "PATCH" | "PUT" | "DELETE";
  body?: unknown;
  skipAuthRedirect?: boolean;
  skipRefresh?: boolean;
  skipMFARedirect?: boolean;
  returnTo?: string;
  /** Sent as Idempotency-Key; reuse it when retrying the same user action. */
  idempotencyKey?: string;
  /** Resolves without data when the answer is a redirect, instead of following it. */
  checkOnly?: boolean;
  /** Overrides the default timeout (15 seconds for writes, none for reads). */
  timeoutMs?: number;
}

function isOffline(): boolean {
  return typeof navigator !== "undefined" && navigator.onLine === false;
}

export async function apiRequest<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const method = options.method ?? "GET";
  const isWrite = method !== "GET";
  const requestId = newRequestID();
  const headers: Record<string, string> = {
    Accept: "application/json",
    "X-Schedora-Client": "web",
    "X-App-Version": APP_VERSION,
    "X-Request-ID": requestId,
  };
  if (options.idempotencyKey) {
    headers["Idempotency-Key"] = options.idempotencyKey;
  }
  let payload: string | FormData | undefined;
  if (options.body instanceof FormData) {
    payload = options.body; // the browser sets the content type with its boundary
  } else if (options.body !== undefined) {
    headers["Content-Type"] = "application/json";
    payload = JSON.stringify(options.body);
  }

  // Writes are disabled while offline, never queued (UFS §2.3, TSP §6.2).
  if (isWrite && isOffline()) {
    throw new NetworkError("offline", requestId);
  }

  const timeoutMs = options.timeoutMs ?? (isWrite ? WRITE_TIMEOUT_MS : undefined);

  const doFetch = async () => {
    const controller = timeoutMs ? new AbortController() : undefined;
    const timer = controller ? setTimeout(() => controller.abort(), timeoutMs) : undefined;
    try {
      const response = await fetch(path, {
        method,
        credentials: "include",
        headers,
        body: payload,
        redirect: options.checkOnly ? "manual" : "follow",
        signal: controller?.signal,
      });
      observe(response);
      return response;
    } catch {
      if (controller?.signal.aborted) {
        throw new NetworkError("timeout", requestId);
      }
      emit({ type: "unreachable", cause: "network" });
      throw new NetworkError("offline", requestId);
    } finally {
      if (timer) {
        clearTimeout(timer);
      }
    }
  };

  let res = await doFetch();

  if (res.status === 401 && !options.skipRefresh && path !== "/v1/auth/refresh") {
    const initialErr = await parseError(res, requestId);
    if (initialErr.code === "SESSION_REVOKED") {
      authHandlers.onSessionRevoked();
      throw initialErr;
    }
    if (initialErr.code === "MFA_REQUIRED") {
      if (!options.skipMFARedirect) {
        const enrolled = Boolean(initialErr.details?.["enrolled"]);
        authHandlers.onMFARequired(enrolled, options.returnTo ?? currentReturnTo());
      }
      throw initialErr;
    }
    if (initialErr.code === "UNAUTHENTICATED") {
      const refreshed = await runSingleFlightRefresh();
      if (refreshed.ok) {
        res = await doFetch();
      } else {
        if (refreshed.sessionRevoked) {
          authHandlers.onSessionRevoked();
          throw new ApiError(401, "SESSION_REVOKED", "This session was signed out.", undefined, undefined, requestId);
        }
        if (refreshed.cause) {
          throw refreshed.cause;
        }
        if (!options.skipAuthRedirect) {
          authHandlers.onUnauthenticated(options.returnTo ?? currentReturnTo());
        }
        throw initialErr;
      }
    } else {
      throw initialErr;
    }
  }

  if (options.checkOnly && res.type === "opaqueredirect") {
    return undefined as T;
  }

  if (!res.ok) {
    const err = await parseError(res, requestId);
    if (err.code === "SESSION_REVOKED") {
      authHandlers.onSessionRevoked();
    } else if (err.code === "MFA_REQUIRED" && !options.skipMFARedirect) {
      const enrolled = Boolean(err.details?.["enrolled"]);
      authHandlers.onMFARequired(enrolled, options.returnTo ?? currentReturnTo());
    }
    throw err;
  }

  const json = (await res.json()) as { success: true; data: T };
  return json.data;
}

const AUTH_PAGES = ["/sign-in", "/verify", "/verify/setup"];

/** The page to come back to; on a sign-in page, the one that sent the person there. */
export function currentReturnTo(): string {
  if (typeof window === "undefined") {
    return "/";
  }
  if (AUTH_PAGES.includes(window.location.pathname)) {
    return sanitizeReturnTo(new URLSearchParams(window.location.search).get("return_to"));
  }
  return `${window.location.pathname}${window.location.search}`;
}

export function sanitizeReturnTo(raw: string | null | undefined, fallback = "/"): string {
  if (!raw) {
    return fallback;
  }
  const trimmed = raw.trim();
  if (!trimmed.startsWith("/") || trimmed.startsWith("//") || trimmed.startsWith("/\\")) {
    return fallback;
  }
  return trimmed;
}

export const authApi = {
  getMe: () => apiRequest<User>("/v1/me", { skipAuthRedirect: true }),
  updateMe: (body: UpdateMeRequest) => apiRequest<User>("/v1/me", { method: "PATCH", body }),
  getMemberships: () => apiRequest<{ items: Membership[] }>("/v1/me/memberships", { skipAuthRedirect: true }),
  listSessions: (cursor?: string | null) => {
    const query = cursor ? `?cursor=${encodeURIComponent(cursor)}` : "";
    return apiRequest<SessionsPageData>(`/v1/me/sessions${query}`);
  },
  revokeSession: (sessionId: string) =>
    apiRequest<Record<string, never>>(`/v1/me/sessions/${encodeURIComponent(sessionId)}`, {
      method: "DELETE",
    }),
  unlinkIdentity: (identityId: string) =>
    apiRequest<Record<string, never>>(`/v1/me/identities/${encodeURIComponent(identityId)}`, {
      method: "DELETE",
    }),
  demoAccounts: () => apiRequest<{ items: DemoAccount[] }>("/v1/auth/demo", { skipAuthRedirect: true, skipRefresh: true }),
  signInDemo: (account: string) =>
    apiRequest<Record<string, never>>("/v1/auth/demo", {
      method: "POST",
      body: { account },
      skipAuthRedirect: true,
      skipRefresh: true,
    }),
  logout: () =>
    apiRequest<Record<string, never>>("/v1/auth/logout", {
      method: "POST",
      skipAuthRedirect: true,
      skipRefresh: true,
    }),
  enrollTotp: () => apiRequest<TOTPEnrollData>("/v1/auth/totp/enroll", { method: "POST" }),
  verifyTotp: (code: string) =>
    apiRequest<TOTPVerifyData>("/v1/auth/totp/verify", {
      method: "POST",
      body: { code },
    }),
  recoverTotp: (recoveryCode: string) =>
    apiRequest<TOTPRecoverData>("/v1/auth/totp/recover", {
      method: "POST",
      body: { recovery_code: recoveryCode },
    }),
  regenerateRecoveryCodes: () =>
    apiRequest<RecoveryCodesData>("/v1/auth/totp/recovery-codes", { method: "POST" }),
};
