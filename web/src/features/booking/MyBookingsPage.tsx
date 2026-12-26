import { useInfiniteQuery } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";

import { Badge } from "@/components/ui/badge";
import { useLowBandwidth } from "../../app/contexts";
import { Button, ButtonLink } from "../../components/Button";
import { DateTile } from "../../components/DateTile";
import { EmptyState } from "../../components/EmptyState";
import { Notice } from "../../components/Notice";
import { ServerErrorPage } from "../../components/StatusPages";
import { Skeleton } from "../../components/Skeleton";
import { bookingApi, type Booking, type BookingScope } from "../../lib/bookingApi";
import { formatDateTime } from "../../lib/format";
import { messages } from "../../lib/messages";
import { describeReadError } from "../../lib/outcomes";
import { useMe } from "../auth/useAuth";
import { SignedIn } from "./BookingGate";
import { statusLabel, statusTone } from "./bookingText";

function Item({ booking: b, myName }: { booking: Booking; myName: string | undefined }) {
  const attendee = b.attendee.display_name === myName ? null : `for ${b.attendee.display_name}`;
  return (
    <li className="flex-nowrap!">
      <DateTile at={b.appointment.start} zone={b.time_zone} />
      <div className="list__main">
        <Link to={`/bookings/${encodeURIComponent(b.id)}`}>
          <strong>{b.service.name}</strong>
        </Link>
        <span className="small">{[b.provider.name, attendee].filter(Boolean).join(", ")}</span>
        <span className="small muted">{formatDateTime(b.appointment.start, b.time_zone)}</span>
      </div>
      <Badge variant={statusTone(b)}>{statusLabel(b)}</Badge>
    </li>
  );
}

function List({ scope }: { scope: BookingScope }) {
  const me = useMe();
  const { pageSize } = useLowBandwidth();
  const query = useInfiniteQuery({
    queryKey: ["bookings", scope, pageSize],
    queryFn: ({ pageParam }) => bookingApi.list(scope, pageSize, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    // This page answers "did my booking go through?": always ask the server.
    staleTime: 0,
    refetchOnWindowFocus: "always",
  });
  if (query.isPending) {
    return <Skeleton />;
  }
  if (query.isError && !query.data) {
    const view = describeReadError(query.error);
    return view.view === "server-error" ? (
      <ServerErrorPage requestId={view.requestId} retrying={query.isFetching} onRetry={() => void query.refetch()} />
    ) : view.view === "inline" ? (
      <Notice tone="warning" role="alert">
        {view.message}
      </Notice>
    ) : null;
  }
  const items = query.data?.pages.flatMap((p) => p.items) ?? [];
  if (items.length === 0) {
    return scope === "upcoming" ? (
      <EmptyState title={messages.noUpcoming} action={<ButtonLink to="/">{messages.findBusiness}</ButtonLink>} />
    ) : (
      <EmptyState title={messages.noPast} />
    );
  }
  return (
    <>
      <ul className="list card">
        {items.map((b) => (
          <Item key={b.id} booking={b} myName={me.data?.display_name} />
        ))}
      </ul>
      {query.hasNextPage ? (
        <div>
          <Button variant="secondary" loading={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
            {messages.loadMore}
          </Button>
        </div>
      ) : null}
    </>
  );
}

/** CUS-01 My bookings. */
export default function MyBookingsPage() {
  const [params] = useSearchParams();
  const scope: BookingScope = params.get("scope") === "past" ? "past" : "upcoming";
  return (
    <SignedIn>
      <section className="page page--column">
        <header className="page__header">
          <h1>{messages.myBookings}</h1>
        </header>
        <nav className="segmented" aria-label="Bookings">
          <Link className="segmented__option" to="/bookings?scope=upcoming" replace aria-current={scope === "upcoming"}>
            Upcoming
          </Link>
          <Link className="segmented__option" to="/bookings?scope=past" replace aria-current={scope === "past"}>
            Past
          </Link>
        </nav>
        <List key={scope} scope={scope} />
      </section>
    </SignedIn>
  );
}
