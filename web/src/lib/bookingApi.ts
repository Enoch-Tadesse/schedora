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
export type Calendar = Schemas["Calendar"];
export type CalendarBooking = Schemas["CalendarBooking"];
export type ProviderBooking = Schemas["ProviderBooking"];
export type DeskAttendee = Schemas["DeskAttendee"];
export type DeskBooking = Schemas["DeskBooking"];
export type DeskBookingRequest = Schemas["CreateProviderBookingRequest"];
export type ClaimCode = Schemas["ClaimCode"];
export type RescheduleBookingRequest = Schemas["RescheduleBookingRequest"];
export type RescheduleProviderBookingRequest = Schemas["RescheduleProviderBookingRequest"];
export type ManagedBooking = Schemas["ManagedBooking"];
export type CancelManagedBookingRequest = Schemas["CancelManagedBookingRequest"];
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
  /** The times a confirmed booking could move to; no staff ID means anyone. */
  rescheduleTimes: (id: string, q: { staffId?: string; fromDate: string; days: number }) =>
    apiRequest<Availability>(
      page(`/v1/bookings/${enc(id)}/availability`, { staff_id: q.staffId, from_date: q.fromDate, days: String(q.days) }),
    ),
  attendees: () => apiRequest<{ items: Attendee[] }>("/v1/me/attendees"),
  claimAttendee: (code: string) => apiRequest<Attendee>("/v1/attendee-claims", { method: "POST", body: { code } }),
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
  reschedule: (bookingId: string, body: RescheduleBookingRequest, idempotencyKey: string) =>
    apiRequest<Booking>(`/v1/bookings/${enc(bookingId)}/reschedule`, { method: "POST", body, idempotencyKey }),
  history: (bookingId: string, cursor?: string) =>
    apiRequest<HistoryPage>(page(`/v1/bookings/${enc(bookingId)}/history`, { cursor })),
};

/** One booking through its manage link; no sign-in (TSP §4.7). */
export const manageApi = {
  get: (token: string) => apiRequest<ManagedBooking>(manage(token)),
  availability: (token: string, staff: "current" | "any", fromDate: string, days: number) =>
    apiRequest<Availability>(page(`${manage(token)}/availability`, { staff, from_date: fromDate, days: String(days) })),
  cancellationPreview: (token: string) => apiRequest<CancellationPreview>(`${manage(token)}/cancellation-preview`),
  cancel: (token: string, body: CancelManagedBookingRequest, idempotencyKey: string) =>
    apiRequest<ManagedBooking>(`${manage(token)}/cancel`, { method: "POST", body, idempotencyKey }),
  reschedule: (token: string, body: RescheduleBookingRequest, idempotencyKey: string) =>
    apiRequest<ManagedBooking>(`${manage(token)}/reschedule`, { method: "POST", body, idempotencyKey }),
};

function manage(token: string): string {
  return `/v1/manage/${enc(token)}`;
}

/** Bookings as the business works on them (TSP §4.17). */
export const deskApi = {
  requests: (providerId: string, limit: number, cursor?: string) =>
    apiRequest<BookingsPage>(page(`/v1/providers/${enc(providerId)}/booking-requests`, { limit: String(limit), cursor })),
  approve: (b: Booking, idempotencyKey: string) =>
    apiRequest<Booking>(deskPath(b, "approve"), { method: "POST", body: { expected_version: b.version }, idempotencyKey }),
  decline: (b: Booking, reason: string, idempotencyKey: string) => endBooking(b, "decline", reason, idempotencyKey),
  cancel: (b: Booking, reason: string, idempotencyKey: string) => endBooking(b, "cancel", reason, idempotencyKey),
  reschedule: (b: Booking, body: RescheduleProviderBookingRequest, idempotencyKey: string) =>
    apiRequest<Booking>(deskPath(b, "reschedule"), { method: "POST", body, idempotencyKey }),
  calendar: (providerId: string, q: { from: string; to: string; staffId?: string }) =>
    apiRequest<Calendar>(page(`${provider(providerId)}/calendar`, { from: q.from, to: q.to, staff_id: q.staffId })),
  booking: (providerId: string, bookingId: string) =>
    apiRequest<ProviderBooking>(`${provider(providerId)}/bookings/${enc(bookingId)}`),
  create: (providerId: string, body: DeskBookingRequest, idempotencyKey: string) =>
    apiRequest<DeskBooking>(`${provider(providerId)}/bookings`, { method: "POST", body, idempotencyKey }),
  attendees: (providerId: string, q: string) =>
    apiRequest<{ items: DeskAttendee[] }>(page(`${provider(providerId)}/attendees`, { q })),
  claimCode: (providerId: string, attendeeId: string) =>
    apiRequest<ClaimCode>(`${provider(providerId)}/attendees/${enc(attendeeId)}/claim-codes`, { method: "POST" }),
  feedLink: (providerId: string, staffId: string) =>
    apiRequest<{ feed_url: string }>(`${provider(providerId)}/staff/${enc(staffId)}/ics-key`, { method: "POST" }),
};

function provider(providerId: string): string {
  return `/v1/providers/${enc(providerId)}`;
}

function endBooking(b: Booking, action: "decline" | "cancel", reason: string, idempotencyKey: string): Promise<Booking> {
  return apiRequest<Booking>(deskPath(b, action), {
    method: "POST",
    body: { expected_version: b.version, reason },
    idempotencyKey,
  });
}

function deskPath(b: Booking, action: string): string {
  return `${provider(b.provider.id)}/bookings/${enc(b.id)}/${action}`;
}
