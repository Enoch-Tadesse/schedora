import { useCallback, useState } from "react";
import { useInfiniteQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";

import { useLowBandwidth, useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import { NotFoundPage } from "../../components/StatusPages";
import { deskApi, type Booking } from "../../lib/bookingApi";
import { formatDateTime, formatMoney } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { localDate } from "../booking/choices";
import { BusinessGate } from "./BusinessGate";
import { ReasonModal } from "./ReasonModal";
import { approvedText, useApprove } from "./useApprove";

function depositState(b: Booking): string | null {
  const amount = formatMoney(b.snapshot.deposit.amount_minor, b.snapshot.deposit.currency);
  switch (b.payment_status) {
    case "awaiting":
      return fillMessage(messages.depositOwed, { amount });
    case "paid":
      return fillMessage(messages.depositPaid, { amount });
    default:
      return null;
  }
}

function Request({ booking: b, reload }: { booking: Booking; reload: () => void }) {
  const { showMessage } = useTopMessage();
  const [declining, setDeclining] = useState(false);
  const action = useApprove(b);
  const decline = useCallback((reason: string, key: string) => deskApi.decline(b, reason, key), [b]);
  const details = [...b.snapshot.options.map((o) => o.name), b.staff.display_name].join(", ");
  const deposit = depositState(b);
  return (
    <li>
      <div className="list__main">
        <Link to={`/business/calendar?date=${localDate(new Date(b.appointment.start), b.time_zone)}&booking=${encodeURIComponent(b.id)}`}>
          {b.attendee.display_name}
        </Link>
        <span>{b.service.name}</span>
        <span className="small">{details}</span>
        <span className="small">{formatDateTime(b.appointment.start, b.time_zone)}</span>
        {deposit ? <span className="small">{deposit}</span> : null}
        {b.expires_at ? (
          <span className="small muted">
            {fillMessage(messages.answerBy, { deadline: formatDateTime(b.expires_at, b.time_zone) })}
          </span>
        ) : null}
        <ActionError failure={action.failure} retryIn={action.retryIn} onRefresh={reload} />
      </div>
      <div className="cluster">
        <Button
          loading={action.pending}
          disabled={!action.canRun}
          aria-label={`${messages.approve} ${b.attendee.display_name}, ${b.service.name}`}
          onClick={async () => {
            const done = await action.run();
            if (done) {
              showMessage(approvedText(done));
              reload();
            }
          }}
        >
          {messages.approve}
        </Button>
        <Button
          variant="secondary"
          disabled={action.pending}
          aria-label={`${messages.decline} ${b.attendee.display_name}, ${b.service.name}`}
          onClick={() => setDeclining(true)}
        >
          {messages.decline}
        </Button>
      </div>
      {declining ? (
        <ReasonModal
          title={messages.declineTitle}
          note={messages.declineDeposit}
          submitLabel={messages.decline}
          send={decline}
          onDone={() => {
            setDeclining(false);
            showMessage(messages.declined);
            reload();
          }}
          onStale={() => {
            setDeclining(false);
            reload();
          }}
          onClose={() => setDeclining(false)}
        />
      ) : null}
    </li>
  );
}

function Requests({ providerId }: { providerId: string }) {
  const queryClient = useQueryClient();
  const [params] = useSearchParams();
  const { pageSize } = useLowBandwidth();
  const key = ["provider", providerId, "requests"];
  const query = useInfiniteQuery({
    queryKey: [...key, pageSize],
    queryFn: ({ pageParam }) => deskApi.requests(providerId, pageSize, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    // Requests arrive and lapse while the page is open.
    staleTime: 0,
    refetchOnWindowFocus: "always",
    refetchInterval: 60_000,
  });
  const reload = () => void queryClient.invalidateQueries({ queryKey: key });
  return (
    <section className="page page--column">
      <header className="page__header">
        <h1>Requests</h1>
      </header>
      {params.get("notice") === "handled" ? <Notice tone="info">{messages.alreadyHandled}</Notice> : null}
      <QueryView query={query} home="/business/calendar">
        {(data) => {
          const items = data.pages.flatMap((p) => p.items);
          return items.length === 0 ? (
            <EmptyState title={messages.noRequests} />
          ) : (
            <ul className="list card">
              {items.map((b) => (
                <Request key={b.id} booking={b} reload={reload} />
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

/** PRV-08 Requests, for owners and receptionists. Deposit claims join in S11. */
export default function RequestsPage() {
  return (
    <BusinessGate>
      {(b) => (b.role === "staff" ? <NotFoundPage home="/business/calendar" /> : <Requests providerId={b.provider.id} />)}
    </BusinessGate>
  );
}
