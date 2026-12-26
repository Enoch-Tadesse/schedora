// Platform admin API (TSP §4.18): the queues, applications, cases and businesses.

import type { components } from "../api/schema";
import { apiRequest } from "./api";
import type { Provider } from "./providerApi";

type Schemas = components["schemas"];
export type AdminQueues = Schemas["AdminQueues"];
export type QueuedApplication = Schemas["QueuedApplication"];
export type ApplicationDetail = Schemas["ApplicationDetail"];
export type AdminCase = Schemas["AdminCase"];
export type AdminCaseDetail = Schemas["AdminCaseDetail"];
export type CaseType = AdminCase["type"];
export type StoredFile = Schemas["Attachment"];

const enc = encodeURIComponent;

function list(path: string, params: Record<string, string>, limit: number, cursor?: string): string {
  const query = new URLSearchParams({ ...params, limit: String(limit) });
  if (cursor) {
    query.set("cursor", cursor);
  }
  return `${path}?${query}`;
}

export const adminApi = {
  queues: () => apiRequest<AdminQueues>("/v1/admin/queues"),
  applications: (limit: number, cursor?: string) =>
    apiRequest<Schemas["QueuedApplicationsPage"]>(list("/v1/admin/provider-applications", { status: "submitted" }, limit, cursor)),
  application: (id: string) => apiRequest<ApplicationDetail>(`/v1/admin/provider-applications/${enc(id)}`),
  decide: (id: string, body: Schemas["ApplicationDecisionRequest"]) =>
    apiRequest<Schemas["Application"]>(`/v1/admin/provider-applications/${enc(id)}/decision`, { method: "POST", body }),
  provider: (id: string) => apiRequest<Provider>(`/v1/admin/providers/${enc(id)}`),
  correct: (id: string, body: Schemas["CorrectProviderRequest"]) =>
    apiRequest<Provider>(`/v1/admin/providers/${enc(id)}`, { method: "PATCH", body }),
  cases: (type: CaseType, limit: number, cursor?: string) =>
    apiRequest<Schemas["AdminCasesPage"]>(list("/v1/admin/cases", { type, status: "open" }, limit, cursor)),
  case: (type: CaseType, id: string) => apiRequest<AdminCaseDetail>(`/v1/admin/cases/${type}/${enc(id)}`),
  resolve: (type: CaseType, id: string, outcome: string, note: string, idempotencyKey: string) =>
    apiRequest<unknown>(`/v1/admin/${type === "dispute" ? "disputes" : "provider-failure-reports"}/${enc(id)}/resolve`, {
      method: "POST",
      body: { outcome, note },
      idempotencyKey,
    }),
};

/** Opens in a new tab: the server redirects to a link that works for five minutes. */
export const fileHref = (id: string) => `/v1/attachments/${enc(id)}`;

/**
 * Opens a file in a new tab once this session may see it: the tab itself can
 * neither refresh the session nor ask for the two-step code. It opens before
 * the check, since browsers only allow that straight from the click.
 */
export async function openFile(id: string): Promise<void> {
  const tab = window.open("", "_blank");
  try {
    await apiRequest<unknown>(fileHref(id), { checkOnly: true });
  } catch (error) {
    tab?.close();
    throw error;
  }
  if (!tab) {
    window.location.assign(fileHref(id));
    return;
  }
  tab.opener = null;
  tab.location.replace(fileHref(id));
}
