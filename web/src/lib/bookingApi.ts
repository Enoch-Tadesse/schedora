// Public provider pages, availability, quotes and customer bookings
// (TSP §4.3 to §4.6).

import type { components } from "../api/schema";
import { apiRequest } from "./api";

type Schemas = components["schemas"];
export type ProviderPage = Schemas["ProviderPage"];
export type ServiceSummary = Schemas["ServiceSummary"];
export type PublicReviewsPage = Schemas["PublicReviewsPage"];
export type PublicReview = Schemas["PublicReview"];
export type Attendee = Schemas["Attendee"];
export type Availability = Schemas["AvailabilityData"];
export type QuoteRequest = Schemas["QuoteRequest"];
export type Quote = Schemas["Quote"];
export type CreateBookingRequest = Schemas["CreateBookingRequest"];
export type Booking = Schemas["Booking"];
export type BookingsPage = Schemas["BookingsPage"];
export type HistoryEntry = Schemas["HistoryEntry"];
export type HistoryPage = Schemas["HistoryPage"];
export type CancellationPreview = Schemas["CancellationPreview"];
export type CancelBookingRequest = Schemas["CancelBookingRequest"];
export type BookingScope = "upcoming" | "past";

export interface AvailabilityQuery {
  serviceId: string;
  optionIds: string[];
  staffId?: string;
  fromDate: string;
  days: number;
}

const enc = encodeURIComponent;

function page(path: string, params: Record<string, string | undefined>): string {
  const search = new URLSearchParams();
  for (const [name, value] of Object.entries(params)) {
    if (value) {
      search.set(name, value);
    }
  }
  const query = search.toString();
  return query ? `${path}?${query}` : path;
}

export const bookingApi = {
  providerPage: (slug: string) => apiRequest<ProviderPage>(`/v1/public/providers/${enc(slug)}`),
  reviews: (slug: string, cursor?: string) =>
    apiRequest<PublicReviewsPage>(page(`/v1/public/providers/${enc(slug)}/reviews`, { cursor })),
  availability: (providerId: string, q: AvailabilityQuery) =>
    apiRequest<Availability>(
      page(`/v1/providers/${enc(providerId)}/availability`, {
        service_id: q.serviceId,
        option_ids: q.optionIds.join(","),
        staff_id: q.staffId,
        from_date: q.fromDate,
        days: String(q.days),
      }),
    ),
  attendees: () => apiRequest<{ items: Attendee[] }>("/v1/me/attendees"),
  quote: (body: QuoteRequest) => apiRequest<Quote>("/v1/quotes", { method: "POST", body }),
  create: (body: CreateBookingRequest, idempotencyKey: string) =>
    apiRequest<Booking>("/v1/bookings", { method: "POST", body, idempotencyKey }),
  list: (scope: BookingScope, limit: number, cursor?: string) =>
    apiRequest<BookingsPage>(page("/v1/bookings", { scope, limit: String(limit), cursor })),
  get: (bookingId: string) => apiRequest<Booking>(`/v1/bookings/${enc(bookingId)}`),
  cancellationPreview: (bookingId: string) =>
    apiRequest<CancellationPreview>(`/v1/bookings/${enc(bookingId)}/cancellation-preview`),
  cancel: (bookingId: string, body: CancelBookingRequest, idempotencyKey: string) =>
    apiRequest<Booking>(`/v1/bookings/${enc(bookingId)}/cancel`, { method: "POST", body, idempotencyKey }),
  history: (bookingId: string, cursor?: string) =>
    apiRequest<HistoryPage>(page(`/v1/bookings/${enc(bookingId)}/history`, { cursor })),
};

/** Bookings as the business works on them (TSP §4.17). */
export const deskApi = {
  requests: (providerId: string, limit: number, cursor?: string) =>
    apiRequest<BookingsPage>(page(`/v1/providers/${enc(providerId)}/booking-requests`, { limit: String(limit), cursor })),
  approve: (b: Booking, idempotencyKey: string) =>
    apiRequest<Booking>(deskPath(b, "approve"), { method: "POST", body: { expected_version: b.version }, idempotencyKey }),
  decline: (b: Booking, reason: string, idempotencyKey: string) =>
    apiRequest<Booking>(deskPath(b, "decline"), {
      method: "POST",
      body: { expected_version: b.version, reason },
      idempotencyKey,
    }),
};

function deskPath(b: Booking, action: string): string {
  return `/v1/providers/${enc(b.provider.id)}/bookings/${enc(b.id)}/${action}`;
}
