import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";

import { useConnectivity, useLowBandwidth } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { QueryView } from "../../components/QueryView";
import { formatDateTime } from "../../lib/format";
import { messages } from "../../lib/messages";
import { notificationApi, type Notification } from "../../lib/notificationApi";
import { describeWriteError } from "../../lib/outcomes";
import { SignedIn } from "../booking/BookingGate";
import { INBOX_KEY } from "./useUnread";

function Item({ item: n, onOpen }: { item: Notification; onOpen: () => void }) {
  return (
    <li>
      <span className="unread-dot" data-on={n.read_at === null} aria-hidden="true" />
      <div className="list__main">
        <Link to={n.deep_link} onClick={onOpen}>
          {n.read_at === null ? <span className="visually-hidden">{messages.unread}: </span> : null}
          <strong>{n.title}</strong>
        </Link>
        <span>{n.body}</span>
        <span className="small muted">{formatDateTime(n.created_at)}</span>
      </div>
    </li>
  );
}

function Inbox() {
  const queryClient = useQueryClient();
  const { pageSize } = useLowBandwidth();
  const { writesDisabled } = useConnectivity();
  const reload = () => queryClient.invalidateQueries({ queryKey: INBOX_KEY });
  const query = useInfiniteQuery({
    queryKey: [...INBOX_KEY, "list", pageSize],
    queryFn: ({ pageParam }) => notificationApi.list(pageSize, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    staleTime: 0,
    refetchOnWindowFocus: "always",
  });
  const read = useMutation({ mutationFn: notificationApi.read, onSuccess: reload });
  const readAll = useMutation({ mutationFn: notificationApi.readAll, onSuccess: reload });
  const unread = query.data?.pages[0]?.unread_count ?? 0;
  return (
    <section className="page page--column">
      <header className="page__header">
        <h1>{messages.inbox}</h1>
      </header>
      <ActionError failure={readAll.isError ? describeWriteError(readAll.error) : null} />
      {unread > 0 && !writesDisabled ? (
        <div>
          <Button variant="secondary" loading={readAll.isPending} onClick={() => readAll.mutate()}>
            {messages.markAllRead}
          </Button>
        </div>
      ) : null}
      <QueryView query={query}>
        {(data) => {
          const items = data.pages.flatMap((p) => p.items);
          return items.length === 0 ? (
            <EmptyState title={messages.noNotifications} />
          ) : (
            <ul className="list card">
              {items.map((n) => (
                <Item key={n.id} item={n} onOpen={() => n.read_at === null && read.mutate(n.id)} />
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

/** CUS-10 Inbox, in every area. */
export default function InboxPage() {
  return (
    <SignedIn>
      <Inbox />
    </SignedIn>
  );
}
