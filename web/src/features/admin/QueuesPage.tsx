import type { ReactNode } from "react";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";

import { useLowBandwidth } from "../../app/contexts";
import { Button } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { QueryView } from "../../components/QueryView";
import { useNow } from "../../hooks/useNow";
import { adminApi, type AdminCase, type CaseType, type QueuedApplication } from "../../lib/adminApi";
import { categoryLabels } from "../../lib/categories";
import { fillMessage, messages } from "../../lib/messages";
import { QUEUE_KEY, queuePath, queues, waitingText, type QueueId } from "./adminText";

const HOUR_MS = 60 * 60_000;

interface Page<T> {
  items: T[];
  next_cursor: string | null;
}

/** One queue, oldest first; items arrive while the page is open. */
function Queue<T>({ id, load, row }: { id: QueueId; load: (limit: number, cursor?: string) => Promise<Page<T>>; row: (item: T) => ReactNode }) {
  const { pageSize } = useLowBandwidth();
  const query = useInfiniteQuery({
    queryKey: [...QUEUE_KEY, id, pageSize],
    queryFn: ({ pageParam }) => load(pageSize, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    staleTime: 0,
    refetchOnWindowFocus: "always",
  });
  return (
    <>
      <QueryView query={query} home="/admin">
        {(data) => {
          const items = data.pages.flatMap((p) => p.items);
          return items.length === 0 ? <EmptyState title={messages.nothingWaiting} /> : <ul className="list card">{items.map(row)}</ul>;
        }}
      </QueryView>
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

function ApplicationRow({ item: { application, provider } }: { item: QueuedApplication }) {
  const now = useNow();
  return (
    <li>
      <div className="list__main">
        <Link to={`/admin/applications/${encodeURIComponent(application.id)}`}>{provider.name}</Link>
        <span>
          {categoryLabels[provider.category] ?? provider.category}, {provider.sub_city}
        </span>
        <span className="small muted">{waitingText((now - Date.parse(application.submitted_at)) / HOUR_MS)}</span>
      </div>
    </li>
  );
}

function CaseRow({ item: c }: { item: AdminCase }) {
  const path = c.type === "dispute" ? "disputes" : "reports";
  return (
    <li>
      <div className="list__main">
        <Link to={`/admin/${path}/${encodeURIComponent(c.id)}`}>
          {fillMessage(messages.caseOf, { customer: c.customer.display_name, provider: c.provider.name })}
        </Link>
        <span className="small muted">{waitingText(c.age_hours)}</span>
      </div>
    </li>
  );
}

const cases = (type: CaseType) => (limit: number, cursor?: string) => adminApi.cases(type, limit, cursor);
const loadDisputes = cases("dispute");
const loadReports = cases("provider_failure_report");

/** ADM-01 Queues; the open queue is in the address. */
export default function QueuesPage() {
  const [params] = useSearchParams();
  const queue: QueueId = queues.find((q) => q.id === params.get("queue"))?.id ?? "applications";
  const counts = useQuery({ queryKey: [...QUEUE_KEY, "counts"], queryFn: adminApi.queues, staleTime: 0, refetchInterval: 60_000 });
  return (
    <section className="page">
      <header className="page__header">
        <h1>{messages.queues}</h1>
      </header>
      <nav className="segmented segmented--counted" aria-label={messages.queues}>
        {queues.map((q) => (
          <Link key={q.id} className="segmented__option" to={queuePath(q.id)} replace aria-current={q.id === queue ? "true" : undefined}>
            {q.label}
            {" "}
            {counts.data ? <span className="segmented__count">{counts.data[q.count]}</span> : null}
          </Link>
        ))}
      </nav>
      {queue === "applications" ? (
        <Queue key={queue} id={queue} load={adminApi.applications} row={(item) => <ApplicationRow key={item.application.id} item={item} />} />
      ) : (
        <Queue key={queue} id={queue} load={queue === "disputes" ? loadDisputes : loadReports} row={(item) => <CaseRow key={item.id} item={item} />} />
      )}
    </section>
  );
}
