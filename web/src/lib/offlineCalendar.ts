// The calendar last loaded for each business, for when the connection drops
// (US-048). It holds names, services and times, never phone numbers, and goes
// with the session or after seven days (TSP §6.2).

import type { Calendar, CalendarBooking } from "./bookingApi";
import { deviceKeys, readDevice } from "./device";

const DATABASE = "schedora-offline";
const STORE = "calendars";
const KEEP_MS = 7 * 24 * 60 * 60_000;

export interface SavedCalendar {
  providerId: string;
  providerName: string;
  userId: string;
  mode: "day" | "week";
  dates: string[];
  calendar: Calendar;
  savedAt: number;
}

/** Field by field, so that nothing the API adds later is stored by accident. */
function withoutContacts(b: CalendarBooking): CalendarBooking {
  return {
    id: b.id,
    version: b.version,
    status: b.status,
    staff_id: b.staff_id,
    appointment: { start: b.appointment.start, end: b.appointment.end },
    staff_blocked: { start: b.staff_blocked.start, end: b.staff_blocked.end },
    service_name: b.service_name,
    attendee: { display_name: b.attendee.display_name, phone_e164: null, phone_verified: false },
    payment_status: b.payment_status,
    open_report: b.open_report,
    reminder_undelivered: false,
    customer_unreachable: false,
    created_by_role: b.created_by_role,
    override_reason: null,
  };
}

export function toSaved(saved: SavedCalendar): SavedCalendar {
  const { time_zone, staff, items, time_off, working, generated_at } = saved.calendar;
  return {
    ...saved,
    calendar: {
      time_zone, staff, working, generated_at,
      items: items.map(withoutContacts),
      time_off: time_off.map((t) => ({ ...t, reason: null })),
    },
  };
}

/** Whether a saved calendar may still be kept for this account and these businesses (null: not known yet). */
export function mayKeep(saved: SavedCalendar, userId: string, providerIds: string[] | null, now: number): boolean {
  return saved.userId === userId && (providerIds === null || providerIds.includes(saved.providerId)) && now - saved.savedAt < KEEP_MS;
}

function done<T>(request: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error ?? new Error("indexedDB request failed"));
  });
}

async function withStore<T>(mode: IDBTransactionMode, run: (store: IDBObjectStore) => Promise<T>): Promise<T | undefined> {
  if (typeof indexedDB === "undefined") {
    return undefined;
  }
  try {
    const opening = indexedDB.open(DATABASE, 1);
    opening.onupgradeneeded = () => opening.result.createObjectStore(STORE, { keyPath: "providerId" });
    const db = await done(opening);
    try {
      return await run(db.transaction(STORE, mode).objectStore(STORE));
    } finally {
      db.close();
    }
  } catch {
    // Storage can be full or blocked (private mode): there is just no offline copy.
    return undefined;
  }
}

export async function saveCalendar(saved: SavedCalendar): Promise<void> {
  await withStore("readwrite", (store) => done(store.put(toSaved(saved))));
}

/** The saved calendar of one business, or else of the business last in use, or else the newest one. */
export async function readCalendar(now: number, providerId?: string): Promise<SavedCalendar | null> {
  const all = await withStore("readonly", (store) => done(store.getAll() as IDBRequest<SavedCalendar[]>));
  const fresh = (all ?? []).filter((s) => now - s.savedAt < KEEP_MS).sort((a, b) => b.savedAt - a.savedAt);
  if (providerId !== undefined) {
    return fresh.find((s) => s.providerId === providerId) ?? null;
  }
  const selected = readDevice(deviceKeys.selectedProvider);
  return fresh.find((s) => s.providerId === selected) ?? fresh[0] ?? null;
}

/** Removes what this account may no longer see, and anything too old. */
export async function pruneCalendars(userId: string, providerIds: string[] | null, now: number): Promise<void> {
  await withStore("readwrite", async (store) => {
    const all = await done(store.getAll() as IDBRequest<SavedCalendar[]>);
    await Promise.all(all.filter((s) => !mayKeep(s, userId, providerIds, now)).map((s) => done(store.delete(s.providerId))));
  });
}

export async function forgetCalendars(): Promise<void> {
  await withStore("readwrite", (store) => done(store.clear()));
}
