// The inbox, this browser's push subscription and failed messages (TSP §4.11).

import type { components } from "../api/schema";
import { apiRequest } from "./api";

type Schemas = components["schemas"];
export type Notification = Schemas["Notification"];
export type NotificationsPage = Schemas["NotificationsPage"];
export type NotificationFailure = Schemas["NotificationFailure"];
export type NotificationFailuresPage = Schemas["NotificationFailuresPage"];
export type SubscriptionRequest = Schemas["CreatePushSubscriptionRequest"];

const enc = encodeURIComponent;
const next = (cursor?: string) => (cursor ? `&cursor=${enc(cursor)}` : "");

export const notificationApi = {
  list: (limit: number, cursor?: string) => apiRequest<NotificationsPage>(`/v1/me/notifications?limit=${limit}${next(cursor)}`),
  unread: async () => (await apiRequest<NotificationsPage>("/v1/me/notifications?limit=1", { skipAuthRedirect: true })).unread_count,
  read: (id: string) => apiRequest<Record<string, never>>(`/v1/me/notifications/${enc(id)}/read`, { method: "POST" }),
  readAll: () => apiRequest<{ updated: number }>("/v1/me/notifications/read-all", { method: "POST" }),
  publicKey: async () => (await apiRequest<{ key: string }>("/v1/push/vapid-public-key")).key,
  subscribe: (body: SubscriptionRequest) =>
    apiRequest<{ id: string }>("/v1/me/push-subscriptions", { method: "POST", body, skipAuthRedirect: true }),
  unsubscribe: (id: string) =>
    apiRequest<Record<string, never>>(`/v1/me/push-subscriptions/${enc(id)}`, { method: "DELETE", skipAuthRedirect: true }),
  failures: (providerId: string, limit: number, cursor?: string) =>
    apiRequest<NotificationFailuresPage>(`/v1/providers/${enc(providerId)}/notification-failures?limit=${limit}${next(cursor)}`),
};
