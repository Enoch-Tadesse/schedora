import { useState } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";

import { Badge } from "@/components/ui/badge";
import { Button, ButtonAnchor, ButtonLink } from "../../components/Button";
import { DateTile } from "../../components/DateTile";
import { Icon } from "../../components/Icon";
import { Notice } from "../../components/Notice";
import { Skeleton } from "../../components/Skeleton";
import { bookingApi, type Booking } from "../../lib/bookingApi";
import { formatDate, formatDateTime, formatMoney, formatTimeRange } from "../../lib/format";
import { messages } from "../../lib/messages";
import { useNow } from "../../hooks/useNow";
import { TurnOnReminders } from "../notifications/RemindersControl";
import { AddToCalendar } from "./AddToCalendar";
import { BookingGate } from "./BookingGate";
import { CancelModal } from "./CancelModal";
import { CaseNotices } from "./CaseNotices";
import {
  areaText,
  blockTexts,
  bookingBlock,
  cancelTermsText,
  canReport,
  deadlineText,
  directionsHref,
  historyLabel,
  paymentLabels,
  reschedulesText,
  statusLabel,
  statusTone,
} from "./bookingText";

function History({ booking }: { booking: Booking }) {
  const query = useInfiniteQuery({
    // The version in the key reloads the list when the booking changes.
    queryKey: ["booking", booking.id, "history", booking.version],
    queryFn: ({ pageParam }) => bookingApi.history(booking.id, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
  });
  return (
    <section className="stack" aria-labelledby="history-title">
      <h2 id="history-title">History</h2>
      {query.isPending ? <Skeleton rows={1} /> : null}
      {query.isError ? (
        <Notice
          tone="danger"
          role="alert"
          action={
            <Button variant="secondary" onClick={() => void query.refetch()}>
              {messages.retry}
            </Button>
          }
        >
          {messages.serverError}
        </Notice>
      ) : null}
      <ol className="list">
        {query.data?.pages
          .flatMap((p) => p.items)
          .map((h) => (
            <li key={h.id}>
              <span className="list__main">
                <strong>{historyLabel(h)}</strong>
                <span className="small muted">
                  {h.actor_display_name}, {formatDateTime(h.created_at, booking.time_zone)}
                </span>
                {h.reason ? <span className="small">{h.reason}</span> : null}
              </span>
            </li>
          ))}
      </ol>
      {query.hasNextPage ? (
        <div>
          <Button variant="secondary" loading={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
            {messages.loadMore}
          </Button>
        </div>
      ) : null}
    </section>
  );
}

const ended: ReadonlyArray<Booking["status"]> = ["declined", "cancelled", "expired", "provider_no_show"];

/** The actions this status allows (UFS §6.5); later stages add theirs here. */
function Actions({ booking: b }: { booking: Booking }) {
  const [cancelling, setCancelling] = useState(false);
  const now = useNow();
  const reportable = canReport(b, now);
  const cancellable = b.status === "pending" || (b.status === "confirmed" && new Date(b.appointment.end).getTime() > now);
  return (
    <>
      {b.status === "pending" ? <p className="small muted">{messages.requestsFixed}</p> : null}
      {cancellable || reportable || ended.includes(b.status) ? (
        <div className="cluster">
          {bookingBlock(b) === null ? (
            <ButtonLink to={`/bookings/${encodeURIComponent(b.id)}/reschedule`}>{messages.reschedule}</ButtonLink>
          ) : null}
          {cancellable ? (
            <Button variant="danger" onClick={() => setCancelling(true)}>
              {messages.cancelBooking}
            </Button>
          ) : null}
          {ended.includes(b.status) ? (
            <ButtonLink to={`/p/${encodeURIComponent(b.provider.slug)}`}>{messages.bookAgain}</ButtonLink>
          ) : null}
          {reportable ? (
            <ButtonLink variant="secondary" to={`/bookings/${encodeURIComponent(b.id)}/report`}>
              {messages.reportProblem}
            </ButtonLink>
          ) : null}
        </div>
      ) : null}
      {cancelling ? <CancelModal booking={b} onClose={() => setCancelling(false)} /> : null}
    </>
  );
}

function Detail({ booking: b }: { booking: Booking }) {
  const money = (m: Booking["balance"]) => formatMoney(m.amount_minor, m.currency);
  const deadline = deadlineText(b);
  const active = b.status === "pending" || b.status === "confirmed";
  const now = useNow();
  const upcoming = b.status === "confirmed" && Date.parse(b.appointment.start) > now;
  const place = `${b.location.landmark}, ${areaText(b.location.sub_city, b.location.woreda)}`;
  return (
    <article className="split">
      <div className="page">
        <header className="flex items-start gap-4 lg:gap-5">
          <DateTile at={b.appointment.start} zone={b.time_zone} className="lg:w-18" />
          <div className="grid gap-1.5">
            <h1>{b.service.name}</h1>
            <p>
              <Link to={`/p/${encodeURIComponent(b.provider.slug)}`}>{b.provider.name}</Link>
            </p>
            <div>
              <Badge variant={statusTone(b)}>{statusLabel(b)}</Badge>
            </div>
          </div>
        </header>
        {deadline ? <Notice tone="info">{deadline}</Notice> : null}
        {b.status_reason ? (
          <Notice tone="info">
            <strong>Reason</strong>
            <p className="prewrap">{b.status_reason}</p>
          </Notice>
        ) : null}
        <CaseNotices booking={b} />
        <dl className="facts card">
          <dt>Date</dt>
          <dd>{formatDate(b.appointment.start, b.time_zone)}</dd>
          <dt>Time</dt>
          <dd>{formatTimeRange(b.appointment.start, b.appointment.end, b.time_zone)}</dd>
          <dt>Staff</dt>
          <dd>{b.staff.display_name}</dd>
          <dt>For</dt>
          <dd>{b.attendee.display_name}</dd>
          {b.snapshot.options.length > 0 ? (
            <>
              <dt>Options</dt>
              <dd>{b.snapshot.options.map((o) => o.name).join(", ")}</dd>
            </>
          ) : null}
          <dt>Place</dt>
          <dd>{place}</dd>
          {b.arrival_notes ? (
            <>
              <dt>On arrival</dt>
              <dd className="prewrap">{b.arrival_notes}</dd>
            </>
          ) : null}
        </dl>
        <div className="cluster">
          <ButtonAnchor href={directionsHref(b.location.lat, b.location.lng)}>
            <Icon name="route" />
            Directions
          </ButtonAnchor>
          <ButtonAnchor href={`tel:${b.provider.business_phone_e164}`}>
            <Icon name="phone" />
            Call {b.provider.business_phone_e164}
          </ButtonAnchor>
          {upcoming ? <AddToCalendar booking={b} /> : null}
          {upcoming || b.status === "pending" ? <TurnOnReminders /> : null}
        </div>
        <History booking={b} />
      </div>
      <div className="split__side card stack">
        <dl className="facts tabular">
          <dt>Total</dt>
          <dd className="text-lg">{money(b.snapshot.total)}</dd>
          {b.payment_status !== "not_required" ? (
            <>
              <dt>Deposit</dt>
              <dd>
                {money(b.snapshot.deposit)}, {paymentLabels[b.payment_status].toLowerCase()}
              </dd>
              <dt>Balance at the business</dt>
              <dd>{money(b.balance)}</dd>
            </>
          ) : null}
        </dl>
        {active ? (
          <section className="stack stack--tight border-t pt-5" aria-labelledby="changes-title">
            <h2 id="changes-title">Changing your mind</h2>
            {b.status === "pending" ? (
              <p>{messages.cancelRequestFree}</p>
            ) : (
              <>
                <p>{cancelTermsText(b.policy, b.time_zone)}</p>
                <p>{bookingBlock(b) === "cutoff" ? blockTexts.cutoff : reschedulesText(b.policy.reschedules_left)}</p>
              </>
            )}
          </section>
        ) : null}
        <Actions booking={b} />
      </div>
    </article>
  );
}

/** CUS-02 Booking detail. */
export default function BookingDetailPage() {
  const { bookingId = "" } = useParams();
  return <BookingGate bookingId={bookingId}>{(b) => <Detail booking={b} />}</BookingGate>;
}
