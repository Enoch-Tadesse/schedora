import { useParams } from "react-router-dom";

import { ButtonLink } from "../../components/Button";
import { Notice } from "../../components/Notice";
import { formatDate, formatMoney, formatTimeRange } from "../../lib/format";
import { OfferReminders } from "../notifications/OfferReminders";
import { AddToCalendar } from "./AddToCalendar";
import { BookingGate } from "./BookingGate";
import { awaitsDeposit, deadlineText, resultHeadline } from "./bookingText";

/** BKG-04 Booking result. */
export default function BookingResultPage() {
  const { bookingId = "" } = useParams();
  return (
    <BookingGate bookingId={bookingId}>
      {(b) => {
        const deadline = deadlineText(b);
        return (
          <section className="page page--narrow">
            <header className="page__header">
              <h1>{resultHeadline(b)}</h1>
              {b.status === "confirmed" ? <p className="page__lede">{b.provider.name} is expecting you.</p> : null}
            </header>
            {deadline ? (
              <Notice tone="info">
                {awaitsDeposit(b)
                  ? `${formatMoney(b.snapshot.deposit.amount_minor, b.snapshot.deposit.currency)} deposit. ${deadline}`
                  : deadline}
              </Notice>
            ) : null}
            <dl className="facts card">
              <dt>Service</dt>
              <dd>{b.service.name}</dd>
              <dt>Staff</dt>
              <dd>{b.staff.display_name}</dd>
              <dt>For</dt>
              <dd>{b.attendee.display_name}</dd>
              <dt>Date</dt>
              <dd>{formatDate(b.appointment.start, b.time_zone)}</dd>
              <dt>Time</dt>
              <dd>{formatTimeRange(b.appointment.start, b.appointment.end, b.time_zone)}</dd>
              <dt>Place</dt>
              <dd>{b.location.landmark}</dd>
              {b.arrival_notes ? (
                <>
                  <dt>On arrival</dt>
                  <dd className="prewrap">{b.arrival_notes}</dd>
                </>
              ) : null}
            </dl>
            <div className="cluster">
              <ButtonLink to={`/bookings/${encodeURIComponent(b.id)}`}>View booking</ButtonLink>
              {b.status === "confirmed" ? <AddToCalendar booking={b} /> : null}
            </div>
            <OfferReminders />
          </section>
        );
      }}
    </BookingGate>
  );
}
