import { useCallback, useEffect, useState } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { useNavigate, useSearchParams } from "react-router-dom";

import { useLowBandwidth, useTopMessage } from "../../app/contexts";
import { Button } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { Notice } from "../../components/Notice";
import { Skeleton } from "../../components/Skeleton";
import { ServerErrorPage } from "../../components/StatusPages";
import { categoryLabels } from "../../lib/categories";
import { messages } from "../../lib/messages";
import { describeReadError, describeWriteError } from "../../lib/outcomes";
import { searchApi, type SearchQuery } from "../../lib/searchApi";
import { AreaModal } from "./AreaModal";
import { areaAt } from "./areas";
import { FiltersDrawer } from "./FiltersDrawer";
import { filterTexts, paramOfField, parseSearch, searchPath } from "./query";
import { ResultCard } from "./ResultCard";
import { useArea } from "./useArea";

function Results({ query: q, onBad }: { query: SearchQuery; onBad: (params: string[]) => void }) {
  const { enabled: lowBandwidth } = useLowBandwidth();
  const query = useInfiniteQuery({
    queryKey: ["search", q, lowBandwidth],
    queryFn: ({ pageParam }) => searchApi.providers(q, lowBandwidth, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
  });

  const refused = query.error ? Object.keys(describeWriteError(query.error).fields ?? {}) : [];
  const bad = refused.map((f) => paramOfField[f]).filter((p) => p !== undefined);
  const badKey = bad.join(",");
  useEffect(() => {
    if (badKey) {
      onBad(badKey.split(","));
    }
  }, [badKey, onBad]);

  if (query.isPending || badKey) {
    return <Skeleton />;
  }
  if (!query.data) {
    const view = describeReadError(query.error);
    return view.view === "server-error" ? (
      <ServerErrorPage requestId={view.requestId} retrying={query.isFetching} onRetry={() => void query.refetch()} />
    ) : view.view === "inline" ? (
      <Notice tone="warning" role="alert">
        {view.message}
      </Notice>
    ) : null;
  }

  const cards = query.data.pages.flatMap((p) => p.items);
  const nearby = query.data.pages[0]?.alternatives?.providers ?? [];
  if (cards.length === 0) {
    return (
      <>
        <EmptyState title={messages.noMatches}>{messages.noMatchesHint}</EmptyState>
        {nearby.length > 0 ? (
          <section className="stack" aria-labelledby="nearby-title">
            <h2 id="nearby-title">{messages.furtherAway}</h2>
            <ul className="plain-list stack">
              {nearby.map((c) => (
                <ResultCard key={c.id} card={c} />
              ))}
            </ul>
          </section>
        ) : null}
      </>
    );
  }
  return (
    <>
      <ul className="plain-list stack" aria-label={messages.searchResults}>
        {cards.map((c) => (
          <ResultCard key={c.id} card={c} />
        ))}
      </ul>
      {query.isFetchNextPageError ? (
        <Notice tone="warning" role="alert">
          {describeWriteError(query.error).message}
        </Notice>
      ) : null}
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

/** PUB-02 Search results. */
export default function SearchPage() {
  const navigate = useNavigate();
  const { showMessage } = useTopMessage();
  const [params, setParams] = useSearchParams();
  const { area: remembered, setArea } = useArea();
  const [open, setOpen] = useState<"area" | "filters" | null>(null);
  const { query, filters, bad } = parseSearch(params);

  // What cannot be used is taken out of the address, with a notice.
  const drop = useCallback(
    (names: string[]) => {
      setParams(
        (current) => {
          const next = new URLSearchParams(current);
          names.forEach((name) => next.delete(name));
          return next;
        },
        { replace: true },
      );
      showMessage(messages.filterRemoved);
    },
    [setParams, showMessage],
  );
  const badKey = bad.join(",");
  useEffect(() => {
    if (badKey) {
      drop(badKey.split(","));
    }
  }, [badKey, drop]);

  // An address without a place uses the last one.
  const start = !query && !badKey && remembered ? searchPath(remembered, filters) : null;
  useEffect(() => {
    if (start) {
      navigate(start, { replace: true });
    }
  }, [start, navigate]);

  const kind = categoryLabels[filters.category];
  const place = query ? (areaAt(query).name ?? messages.yourLocation) : null;
  const active = [kind, place, ...filterTexts(filters)].filter((text) => typeof text === "string");

  return (
    <section className="page">
      <header className="page__header">
        <h1>{messages.searchResults}</h1>
        {query ? (
          <ul className="cluster plain-list" aria-label={messages.activeFilters}>
            {active.map((text) => (
              <li key={text} className="chip">
                {text}
              </li>
            ))}
          </ul>
        ) : null}
      </header>
      <div className="cluster">
        <Button variant="secondary" onClick={() => setOpen("filters")}>
          {messages.filters}
        </Button>
        <Button variant="secondary" onClick={() => setOpen("area")}>
          {query ? messages.changeArea : messages.chooseArea}
        </Button>
      </div>
      {query ? <Results query={query} onBad={drop} /> : <EmptyState title={messages.whereToSearch}>{messages.whereToSearchHint}</EmptyState>}
      {open === "filters" ? (
        <FiltersDrawer
          filters={filters}
          onApply={(next) => {
            setOpen(null);
            navigate(searchPath(query, next));
          }}
          onClose={() => setOpen(null)}
        />
      ) : null}
      {open === "area" ? (
        <AreaModal
          onChoose={(chosen) => {
            setOpen(null);
            navigate(searchPath(setArea(chosen), filters));
          }}
          onClose={() => setOpen(null)}
        />
      ) : null}
    </section>
  );
}
