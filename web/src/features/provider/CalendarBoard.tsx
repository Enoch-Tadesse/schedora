import type { CSSProperties } from "react";

import { Badge } from "@/components/ui/badge";
import { EmptyState } from "../../components/EmptyState";
import { Icon } from "../../components/Icon";
import type { Calendar, CalendarBooking } from "../../lib/bookingApi";
import { formatTime, formatTimeRange } from "../../lib/format";
import { messages } from "../../lib/messages";
import { localDate } from "../booking/choices";
import { statusLabel, statusTone } from "../booking/bookingText";
import { bookingFlags, bookingsOn, dayOffLabel, daySegments, dayTitle, gridHours, localTime, placeSegments, type CalendarMode, type Segment, type Span } from "./calendar";
import type { Prefill } from "./NewBookingDrawer";

export interface Handlers {
  /** Undefined for the saved calendar: details need the connection. */
  open?: (bookingId: string) => void;
  /** Undefined for the staff role and while offline: free time is then only shown. */
  book?: (prefill: Prefill) => void;
}

const HOUR = 3_600_000;
const minutes = (ms: number) => Math.round(ms / 60_000);

const hourLabel = (at: number, zone: string) => new Intl.DateTimeFormat("en-US", { timeZone: zone, hour: "numeric" }).format(at);

/** Minutes into the grid and its lanes, read by the stylesheet; a phone shows a plain list and ignores them. */
type Place = CSSProperties;
const vars = (values: Record<string, number>) => values as Place;

function BookingItem({ booking: b, zone, staffName, open, place }: { booking: CalendarBooking; zone: string; staffName?: string; open: Handlers["open"]; place?: Place }) {
  // The calendar has no awaiting_approval: only a missing deposit is named by its flag.
  const status = { status: b.status, payment_status: b.payment_status, awaiting_approval: true };
  const flags = bookingFlags(b);
  const content = (
    <>
      <span className="small tabular cal-item__range">{formatTimeRange(b.appointment.start, b.appointment.end, zone)}</span>
      <span className="small tabular cal-item__start" aria-hidden="true">
        {formatTime(b.appointment.start, zone)}
      </span>
      <strong>{b.attendee.display_name}</strong>
      <span className="small">
        {b.service_name}
        {staffName ? `, ${staffName}` : ""}
      </span>
      <span className="cluster">
        <Badge variant={statusTone(b)}>{statusLabel(status)}</Badge>
        {flags.map((f) => (
          <Badge key={f} variant="warning" className="cal-flag">
            <Icon name="alert" />
            <span>{f}</span>
          </Badge>
        ))}
      </span>
    </>
  );
  return (
    <li style={place}>
      {open ? (
        <button type="button" className="cal-item" data-status={b.status} title={[b.attendee.display_name, b.service_name, ...flags].join(", ")} onClick={() => open(b.id)}>
          {content}
        </button>
      ) : (
        <div className="cal-item" data-status={b.status}>
          {content}
        </div>
      )}
    </li>
  );
}

function SegmentItem({ segment: s, zone, staff, on, place }: { segment: Segment; zone: string; staff: { id: string; display_name: string }; on: Handlers; place: Place }) {
  if (s.kind === "booking") {
    return <BookingItem booking={s.booking} zone={zone} open={on.open} place={place} />;
  }
  const range = formatTimeRange(s.start, s.end, zone);
  if (s.kind === "closed") {
    return (
      <li className="cal-gap small" style={place}>
        <span>{s.label}</span>
        <span className="tabular">{range}</span>
      </li>
    );
  }
  const book = on.book;
  if (!book) {
    return (
      <li className="cal-gap cal-gap--free small" style={place}>
        <span>{messages.free}</span>
        <span className="tabular">{range}</span>
      </li>
    );
  }
  return (
    <li style={place}>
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
function StaffDay({ cal, staff, date, title, now, on, hours }: { cal: Calendar; staff: { id: string; display_name: string }; date: string; title: string; now: number; on: Handlers; hours: Span }) {
  const segments = daySegments(cal, staff.id, date, now);
  const off = dayOffLabel(cal, staff.id, date);
  return (
    <section className="cal-column" aria-label={title}>
      <header>
        <h2>{title}</h2>
        {off ? <p className="small muted">{off}</p> : null}
      </header>
      <ol className="cal-list" style={vars({ "--span": minutes(hours.end - hours.start) })}>
        {placeSegments(segments).map(({ segment: s, lane, lanes }) => (
          <SegmentItem
            key={`${s.kind}-${s.start}-${s.kind === "booking" ? s.booking.id : ""}`}
            place={vars({ "--from": minutes(s.start - hours.start), "--len": minutes(s.end - s.start), "--lane": lane, "--lanes": lanes })}
            segment={s}
            zone={cal.time_zone}
            staff={staff}
            on={on}
          />
        ))}
        {now > hours.start && now < hours.end ? <li className="cal-now" aria-hidden="true" style={vars({ "--from": minutes(now - hours.start) })} /> : null}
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

export function Board({ cal, mode, dates, on }: { cal: Calendar; mode: CalendarMode; dates: string[]; on: Handlers }) {
  // Time passes while the page is open; each refresh of the data moves this on.
  const now = Date.parse(cal.generated_at);
  if (cal.staff.length === 0) {
    return <EmptyState title={messages.noStaff} />;
  }
  const only = cal.staff.length === 1 ? cal.staff[0] : undefined;
  const day = dates[0] ?? "";
  const hours = gridHours(cal, day);
  const [first, count] = [hours.start, Math.round((hours.end - hours.start) / HOUR)];
  return (
    <>
      {cal.items.length === 0 ? <p>{messages.noBookings}</p> : null}
      <div
        className="cal-board"
        // The day grid scrolls inside its frame, also from the keyboard.
        role="group"
        aria-label={messages.calendar}
        tabIndex={mode === "day" ? 0 : undefined}
        data-grid={mode === "day" || undefined}
        data-week={mode === "week" || undefined}
        style={vars({ "--columns": cal.staff.length })}
      >
        {mode === "day" ? (
          <div className="cal-hours" aria-hidden="true">
            {Array.from({ length: count }, (_, i) => (
              <span key={i}>{hourLabel(first + i * HOUR, cal.time_zone)}</span>
            ))}
          </div>
        ) : null}
        {mode === "day"
          ? cal.staff.map((s) => (
              <StaffDay key={s.id} cal={cal} staff={s} date={day} title={s.display_name} now={now} on={on} hours={hours} />
            ))
          : dates.map((d) =>
              only ? (
                <StaffDay key={d} cal={cal} staff={only} date={d} title={dayTitle(d, "short")} now={now} on={on} hours={hours} />
              ) : (
                <TeamDay key={d} cal={cal} date={d} open={on.open} />
              ),
            )}
      </div>
    </>
  );
}
