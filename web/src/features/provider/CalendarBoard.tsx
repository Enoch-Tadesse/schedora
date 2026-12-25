import { EmptyState } from "../../components/EmptyState";
import type { Calendar, CalendarBooking } from "../../lib/bookingApi";
import { formatTimeRange } from "../../lib/format";
import { messages } from "../../lib/messages";
import { localDate } from "../booking/choices";
import { statusLabel, statusTone } from "../booking/bookingText";
import { bookingFlags, bookingsOn, dayOffLabel, daySegments, dayTitle, localTime, type CalendarMode, type Segment } from "./calendar";
import type { Prefill } from "./NewBookingDrawer";

export interface Handlers {
  /** Undefined for the saved calendar: details need the connection. */
  open?: (bookingId: string) => void;
  /** Undefined for the staff role and while offline: free time is then only shown. */
  book?: (prefill: Prefill) => void;
}

function BookingItem({ booking: b, zone, staffName, open }: { booking: CalendarBooking; zone: string; staffName?: string; open: Handlers["open"] }) {
  // The calendar has no awaiting_approval: only a missing deposit is named by its flag.
  const status = { status: b.status, payment_status: b.payment_status, awaiting_approval: true };
  const content = (
    <>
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
    </>
  );
  return (
    <li>
      {open ? (
        <button type="button" className="cal-item" data-status={b.status} onClick={() => open(b.id)}>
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

export function Board({ cal, mode, dates, on }: { cal: Calendar; mode: CalendarMode; dates: string[]; on: Handlers }) {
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
