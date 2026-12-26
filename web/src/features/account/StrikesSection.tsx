import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";

import { ActionError } from "../../components/ActionError";
import { Notice } from "../../components/Notice";
import { Skeleton } from "../../components/Skeleton";
import { caseApi, type Strike } from "../../lib/bookingApi";
import { formatDate, formatDateTime } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { describeWriteError } from "../../lib/outcomes";

const DEPOSIT_AT = 3;

function strikeText(s: Strike): string {
  switch (s.status) {
    case "pending":
      return fillMessage(messages.strikePending, { date: formatDateTime(s.activates_at) });
    case "active":
      return fillMessage(messages.strikeActive, { date: formatDate(s.expires_at) });
    case "voided":
      return s.voided_reason ? `${messages.strikeVoided}: ${s.voided_reason}` : messages.strikeVoided;
    case "expired":
      return messages.strikeExpired;
  }
}

function count(n: number): string {
  return n === 1 ? messages.oneActiveStrike : fillMessage(messages.activeStrikes, { count: n });
}

/** The penalties of CUS-11: how many strikes count, what that means, and each one. */
export function StrikesSection({ underReview }: { underReview: boolean }) {
  const query = useQuery({ queryKey: ["strikes"], queryFn: caseApi.strikes });
  const active = query.data?.active_count ?? 0;
  const meaning = underReview ? messages.strikeReview : active >= DEPOSIT_AT ? messages.strikeDeposit : null;
  return (
    <section className="card" aria-labelledby="penalties-heading">
      <h2 id="penalties-heading">{messages.penalties}</h2>
      {meaning ? <Notice tone="warning">{meaning}</Notice> : null}
      {query.isPending ? <Skeleton rows={1} /> : null}
      <ActionError
        failure={query.isError ? { ...describeWriteError(query.error), message: messages.serverError, refresh: true } : null}
        onRefresh={() => void query.refetch()}
      />
      {query.data ? <p className="muted">{active === 0 && query.data.items.length === 0 ? messages.noStrikes : count(active)}</p> : null}
      {query.data && query.data.items.length > 0 ? (
        <ul className="list">
          {query.data.items.map((s) => (
            <li key={s.id} className="list__row">
              <span className="list__main">
                <strong>{s.booking_id ? messages.strikeFor : messages.strikeCarried}</strong>
                <span className="small muted">{strikeText(s)}</span>
              </span>
              {s.booking_id ? <Link to={`/bookings/${encodeURIComponent(s.booking_id)}`}>{messages.viewBooking}</Link> : null}
            </li>
          ))}
        </ul>
      ) : null}
    </section>
  );
}
