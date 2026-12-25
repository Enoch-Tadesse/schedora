import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";

import { useLowBandwidth } from "../../app/contexts";
import { Button } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { QueryView } from "../../components/QueryView";
import { NotFoundPage } from "../../components/StatusPages";
import { formatDateTime } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { notificationApi, type NotificationFailure } from "../../lib/notificationApi";
import { localDate } from "../booking/choices";
import { BusinessGate } from "./BusinessGate";
import { failureLabel } from "./failureText";

function Failure({ item: f, zone }: { item: NotificationFailure; zone: string }) {
  const date = localDate(new Date(f.appointment_start), zone);
  return (
    <li>
      <div className="list__main">
        <strong>{f.customer_first_name}</strong>
        <span>{fillMessage(messages.failedFor, { service: f.service_name, time: formatDateTime(f.appointment_start, zone) })}</span>
        <span className="small muted">
          {fillMessage(messages.failedAt, { message: failureLabel(f.type), time: formatDateTime(f.failed_at, zone) })}
        </span>
        {f.customer_phone_e164 ? null : <span className="small">{messages.noPhone}</span>}
      </div>
      <div className="cluster">
        {f.customer_phone_e164 ? (
          <a className="button button--primary" href={`tel:${f.customer_phone_e164}`} aria-label={`${messages.call} ${f.customer_first_name}`}>
            {messages.call}
          </a>
        ) : null}
        <Link className="button button--secondary" to={`/business/calendar?date=${date}&booking=${encodeURIComponent(f.booking_id)}`}>
          {messages.openBooking}
        </Link>
      </div>
    </li>
  );
}

function Failures({ providerId }: { providerId: string }) {
  const { pageSize } = useLowBandwidth();
  const query = useInfiniteQuery({
    queryKey: ["provider", providerId, "notification-failures", pageSize],
    queryFn: ({ pageParam }) => notificationApi.failures(providerId, pageSize, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    staleTime: 0,
  });
  return (
    <section className="page">
      <header className="page__header">
        <h1>{messages.failedNotifications}</h1>
        <p className="page__lede">{messages.failedHint}</p>
      </header>
      <QueryView query={query} home="/business/calendar">
        {(data) => {
          const items = data.pages.flatMap((p) => p.items);
          return items.length === 0 ? (
            <EmptyState title={messages.everyoneReached} />
          ) : (
            <ul className="list card">
              {items.map((f) => (
                <Failure key={f.notification_id} item={f} zone={data.pages[0]?.time_zone ?? "Africa/Addis_Ababa"} />
              ))}
            </ul>
          );
        }}
      </QueryView>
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

/** PRV-37 Failed notifications, for owners and receptionists. */
export default function FailedNotificationsPage() {
  return (
    <BusinessGate>
      {(b) => (b.role === "staff" ? <NotFoundPage home="/business/calendar" /> : <Failures providerId={b.provider.id} />)}
    </BusinessGate>
  );
}
