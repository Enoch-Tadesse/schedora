import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearchParams } from "react-router-dom";

import { useConnectivity } from "../../app/contexts";
import { Button } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { Field, SelectField } from "../../components/Field";
import { QueryView } from "../../components/QueryView";
import type { Membership } from "../../lib/api";
import { deskApi, type Calendar, type CalendarBooking } from "../../lib/bookingApi";
import { DEFAULT_ZONE, formatDate, formatTimeRange } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { addDays, localDate } from "../booking/choices";
import { statusLabel, statusTone } from "../booking/bookingText";
import type { SchedulesState } from "../schedules/draft";
import { BookingPanel } from "./BookingPanel";
import { BusinessGate } from "./BusinessGate";
import { useStaff } from "./business";
import {
  bookingFlags,
  bookingsOn,
  calendarDates,
  dayOffLabel,
  daySegments,
  isDate,
  localTime,
  type CalendarMode,
  type Segment,
} from "./calendar";
import { NewBookingDrawer, type Prefill } from "./NewBookingDrawer";

/** Noon UTC falls on the same calendar day in every zone the product serves. */
const dayTitle = (date: string, style: "long" | "short") => formatDate(`${date}T12:00:00Z`, "UTC", style);

/** How often an open calendar looks for changes made elsewhere. */
const REFRESH_MS = 60_000;

/** "Next day" shown as "Next": the view next to it says the rest. */
function Short({ text }: { text: string }) {
  const cut = text.indexOf(" ");
  return (
    <>
      {text.slice(0, cut)}
      <span className="visually-hidden">{text.slice(cut)}</span>
    </>
  );
}

interface Handlers {
  open: (bookingId: string) => void;
  /** Undefined for the staff role and while offline: free time is then only shown. */
  book?: (prefill: Prefill) => void;
}

function BookingItem({ booking: b, zone, staffName, open }: { booking: CalendarBooking; zone: string; staffName?: string; open: Handlers["open"] }) {
  // The calendar has no awaiting_approval: only a missing deposit is named by its flag.
  const status = { status: b.status, payment_status: b.payment_status, awaiting_approval: true };
  return (
    <li>
      <button type="button" className="cal-item" data-status={b.status} onClick={() => open(b.id)}>
        <span className="small tabular">{formatTimeRange(b.appointment.start, b.appointment.end, zone)}</span>
        <strong>{b.attendee.display_name}</strong>
        <span className="small">
          {b.service_name}
          {staffName ? `, ${staffName}` : ""}
        </span>
        <span className="cluster">
          <span className={statusTone(b)}>{statusLabel(status)}</span>
          {bookingFlags(b).map((f) => (
            <span key={f} className="chip chip--warning">
              {f}
            </span>
          ))}
        </span>
      </button>
    </li>
  );
}

function SegmentItem({ segment: s, zone, staff, on }: { segment: Segment; zone: string; staff: { id: string; display_name: string }; on: Handlers }) {
  if (s.kind === "booking") {
    return <BookingItem booking={s.booking} zone={zone} open={on.open} />;
  }
  const range = formatTimeRange(s.start, s.end, zone);
  if (s.kind === "closed") {
    return (
      <li className="cal-gap small">
        <span>{s.label}</span>
        <span className="tabular">{range}</span>
      </li>
    );
  }
  const book = on.book;
  if (!book) {
    return (
      <li className="cal-gap cal-gap--free small">
        <span>{messages.free}</span>
        <span className="tabular">{range}</span>
      </li>
    );
  }
  return (
    <li>
      <button
        type="button"
        className="cal-gap cal-gap--free small"
        onClick={() => book({ date: localDate(new Date(s.start), zone), time: localTime(s.start, zone), staffId: staff.id })}
      >
        <span>
          {messages.free}
          <span className="visually-hidden">, {messages.newBooking}, {staff.display_name}</span>
        </span>
        <span className="tabular">{range}</span>
      </button>
    </li>
  );
}

/** One staff member on one date, with free and unavailable time. */
function StaffDay({ cal, staff, date, title, now, on }: { cal: Calendar; staff: { id: string; display_name: string }; date: string; title: string; now: number; on: Handlers }) {
  const segments = daySegments(cal, staff.id, date, now);
  const off = dayOffLabel(cal, staff.id, date);
  return (
    <section className="cal-column" aria-label={title}>
      <h2>{title}</h2>
      {off ? <p className="small muted">{off}</p> : null}
      <ol className="cal-list">
        {segments.map((s) => (
          <SegmentItem key={`${s.kind}-${s.start}-${s.kind === "booking" ? s.booking.id : ""}`} segment={s} zone={cal.time_zone} staff={staff} on={on} />
        ))}
      </ol>
    </section>
  );
}

/** Everyone's bookings on one date of the week view. */
function TeamDay({ cal, date, open }: { cal: Calendar; date: string; open: Handlers["open"] }) {
  const items = bookingsOn(cal, date);
  const names = new Map(cal.staff.map((s) => [s.id, s.display_name]));
  const title = dayTitle(date, "short");
  return (
    <section className="cal-column" aria-label={title}>
      <h2>{title}</h2>
      {items.length === 0 ? <p className="small muted">{messages.noBookings}</p> : null}
      <ol className="cal-list">
        {items.map((b) => (
          <BookingItem key={b.id} booking={b} zone={cal.time_zone} staffName={names.get(b.staff_id)} open={open} />
        ))}
      </ol>
    </section>
  );
}

function Board({ cal, mode, dates, on }: { cal: Calendar; mode: CalendarMode; dates: string[]; on: Handlers }) {
  // Time passes while the page is open; each refresh of the data moves this on.
  const now = Date.parse(cal.generated_at);
  if (cal.staff.length === 0) {
    return <EmptyState title={messages.noStaff} />;
  }
  const only = cal.staff.length === 1 ? cal.staff[0] : undefined;
  return (
    <>
      {cal.items.length === 0 ? <p>{messages.noBookings}</p> : null}
      <div className="cal-board">
        {mode === "day"
          ? cal.staff.map((s) => (
              <StaffDay key={s.id} cal={cal} staff={s} date={dates[0] ?? ""} title={s.display_name} now={now} on={on} />
            ))
          : dates.map((d) =>
              only ? (
                <StaffDay key={d} cal={cal} staff={only} date={d} title={dayTitle(d, "short")} now={now} on={on} />
              ) : (
                <TeamDay key={d} cal={cal} date={d} open={on.open} />
              ),
            )}
      </div>
    </>
  );
}

const REQUESTS_COUNTED = 20;

function RequestsLink({ providerId }: { providerId: string }) {
  const query = useQuery({
    queryKey: ["provider", providerId, "requests", "count"],
    queryFn: () => deskApi.requests(providerId, REQUESTS_COUNTED),
    refetchInterval: REFRESH_MS,
  });
  const count = query.data?.items.length ?? 0;
  if (count === 0) {
    return null;
  }
  const shown = query.data?.next_cursor ? `${count}+` : String(count);
  return (
    <p>
      <Link to="/business/requests">
        {count === 1 ? messages.oneRequestWaiting : fillMessage(messages.requestsWaiting, { count: shown })}
      </Link>
    </p>
  );
}

function CalendarScreen({ business }: { business: Membership }) {
  const providerId = business.provider.id;
  const desk = business.role !== "staff";
  const { writesDisabled } = useConnectivity();
  const [params, setParams] = useSearchParams();
  const [drawer, setDrawer] = useState<Prefill | null>(null);
  const navigate = useNavigate();

  const today = localDate(new Date(), DEFAULT_ZONE);
  const asked = params.get("date");
  const date = isDate(asked) ? asked : today;
  const mode: CalendarMode = params.get("view") === "week" ? "week" : "day";
  const staffId = desk ? (params.get("staff") ?? "") : "";
  const bookingId = params.get("booking");
  const dates = calendarDates(date, mode);
  const from = dates[0] ?? date;
  const to = dates[dates.length - 1] ?? date;

  const update = (changes: Record<string, string | null>, replace = true) =>
    setParams(
      (current) => {
        const next = new URLSearchParams(current);
        for (const [name, value] of Object.entries(changes)) {
          if (value) {
            next.set(name, value);
          } else {
            next.delete(name);
          }
        }
        return next;
      },
      { replace },
    );

  const staff = useStaff(providerId, desk);
  const query = useQuery({
    queryKey: ["provider", providerId, "calendar", from, to, staffId],
    queryFn: () => deskApi.calendar(providerId, { from, to, staffId }),
    staleTime: 0,
    refetchOnWindowFocus: "always",
    refetchInterval: REFRESH_MS,
  });
  const book = desk && !writesDisabled && (staff.data?.length ?? 0) > 0 ? setDrawer : undefined;
  const markAbsent = (id: string) => {
    const state: SchedulesState = { editor: { kind: "time-off", staffId: id, absent: true } };
    navigate(`/business/schedules?staff=${encodeURIComponent(id)}`, { state });
  };
  const step = mode === "week" ? 7 : 1;
  const heading = mode === "week" ? `${dayTitle(from, "short")} to ${dayTitle(to, "short")}` : dayTitle(date, "long");

  return (
    <section className="page">
      <header className="page__header">
        <h1>Calendar</h1>
        <p>{heading}</p>
      </header>
      <div className="cal-tools">
        <div className="cluster">
          <Button variant="secondary" onClick={() => update({ date: addDays(date, -step) })}>
            <Short text={mode === "week" ? messages.previousWeek : messages.previousDay} />
          </Button>
          <Button variant="secondary" onClick={() => update({ date: null })}>
            {messages.today}
          </Button>
          <Button variant="secondary" onClick={() => update({ date: addDays(date, step) })}>
            <Short text={mode === "week" ? messages.nextWeek : messages.nextDay} />
          </Button>
        </div>
        <Field label="Date" type="date" value={date} onChange={(e) => isDate(e.target.value) && update({ date: e.target.value })} />
        <div className="segmented" role="group" aria-label="View">
          {(["day", "week"] as const).map((m) => (
            <button
              key={m}
              type="button"
              className="segmented__option"
              aria-pressed={mode === m}
              onClick={() => update({ view: m === "week" ? "week" : null })}
            >
              {m === "week" ? "Week" : "Day"}
            </button>
          ))}
        </div>
        {(staff.data?.length ?? 0) > 1 ? (
          <SelectField label="Staff" value={staffId} onChange={(e) => update({ staff: e.target.value || null })}>
            <option value="">{messages.allStaff}</option>
            {staff.data?.map((s) => (
              <option key={s.id} value={s.id}>
                {s.display_name}
              </option>
            ))}
          </SelectField>
        ) : null}
        {book ? <Button onClick={() => book({ date, time: "", staffId })}>{messages.newBooking}</Button> : null}
        {book ? (
          <Button variant="secondary" onClick={() => markAbsent(staffId || (staff.data?.[0]?.id ?? ""))}>
            {messages.markAbsent}
          </Button>
        ) : null}
      </div>
      {desk ? <RequestsLink providerId={providerId} /> : null}
      <QueryView query={query}>
        {(cal) => <Board cal={cal} mode={mode} dates={dates} on={{ open: (id) => update({ booking: id }, false), book }} />}
      </QueryView>
      {bookingId ? (
        <BookingPanel key={bookingId} providerId={providerId} bookingId={bookingId} desk={desk} onClose={() => update({ booking: null })} />
      ) : null}
      {drawer ? (
        <NewBookingDrawer
          providerId={providerId}
          zone={query.data?.time_zone ?? DEFAULT_ZONE}
          staff={staff.data ?? []}
          prefill={drawer}
          onSaved={(id, day) => {
            setDrawer(null);
            update({ booking: id, date: day }, false);
          }}
          onClose={() => setDrawer(null)}
        />
      ) : null}
    </section>
  );
}

/** PRV-04 Calendar, for every role; the API limits the staff role to its own. */
export default function CalendarPage() {
  return <BusinessGate>{(b) => <CalendarScreen key={b.provider.id} business={b} />}</BusinessGate>;
}
