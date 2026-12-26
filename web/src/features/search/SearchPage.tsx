import { lazy, Suspense, useCallback, useEffect, useMemo, useState } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { useNavigate, useSearchParams } from "react-router-dom";

import { useLowBandwidth, useTopMessage } from "../../app/contexts";
import { Badge } from "@/components/ui/badge";
import { Button } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { Icon } from "../../components/Icon";
import { Notice } from "../../components/Notice";
import { Skeleton } from "../../components/Skeleton";
import { ServerErrorPage } from "../../components/StatusPages";
import { DESKTOP, useMediaQuery } from "../../hooks/useMediaQuery";
import { categoryLabels } from "../../lib/categories";
import { fillMessage, messages } from "../../lib/messages";
import { describeReadError, describeWriteError } from "../../lib/outcomes";
import { searchApi, type ProviderCard, type SearchQuery } from "../../lib/searchApi";
import { AreaModal } from "./AreaModal";
import { areaAt } from "./areas";
import { FiltersDrawer } from "./FiltersDrawer";
import { filterTexts, paramOfField, parseSearch, searchPath } from "./query";
import { ResultCard } from "./ResultCard";
import { useArea } from "./useArea";

const ResultsMap = lazy(() => import("../../components/ResultsMap"));

interface ResultsProps {
  query: SearchQuery;
  onBad: (params: string[]) => void;
  /** Tells the map what the list holds. */
  onCards: (cards: ProviderCard[]) => void;
  onPoint: (id: string | null) => void;
}

const NO_CARDS: ProviderCard[] = [];

function Results({ query: q, onBad, onCards, onPoint }: ResultsProps) {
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

  const data = query.data;
  const cards = useMemo(() => data?.pages.flatMap((p) => p.items) ?? NO_CARDS, [data]);
  const nearby = data?.pages[0]?.alternatives?.providers ?? NO_CARDS;
  const shown = cards.length > 0 ? cards : nearby;
  useEffect(() => onCards(shown), [shown, onCards]);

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

  if (cards.length === 0) {
    return (
      <>
        <EmptyState title={messages.noMatches}>{messages.noMatchesHint}</EmptyState>
        {nearby.length > 0 ? (
          <section className="stack" aria-labelledby="nearby-title">
            <h2 id="nearby-title">{messages.furtherAway}</h2>
            <ul className="results">
              {nearby.map((c) => (
                <ResultCard key={c.id} card={c} onPoint={onPoint} />
              ))}
            </ul>
          </section>
        ) : null}
      </>
    );
  }
  return (
    <>
      <ul className="results" aria-label={messages.searchResults}>
        {cards.map((c) => (
          <ResultCard key={c.id} card={c} onPoint={onPoint} />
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
      ) : (
        <p className="small muted">{fillMessage(messages.lastResults, { km: q.radiusKm })}</p>
      )}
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
  const { enabled: lowBandwidth } = useLowBandwidth();
  const withMap = useMediaQuery(DESKTOP) && !lowBandwidth && query !== null;
  const [cards, setCards] = useState<ProviderCard[]>(NO_CARDS);
  const [pointed, setPointed] = useState<string | null>(null);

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
    <section className={withMap ? "bleed search search--map" : "bleed search"}>
      <div className="search__list">
        <header className="grid gap-4">
          <h1>{messages.searchResults}</h1>
          <div className="cluster">
            <Button variant="secondary" onClick={() => setOpen("filters")}>
              <Icon name="limits" />
              {messages.filters}
            </Button>
            <Button variant="secondary" onClick={() => setOpen("area")}>
              <Icon name="pin" />
              {query ? messages.changeArea : messages.chooseArea}
            </Button>
          </div>
          {query ? (
            <ul className="flex flex-wrap gap-2" aria-label={messages.activeFilters}>
              {active.map((text) => (
                <Badge key={text} asChild className="min-h-7 px-2.5 text-sm">
                  <li>{text}</li>
                </Badge>
              ))}
            </ul>
          ) : null}
        </header>
        {query ? (
          <Results query={query} onBad={drop} onCards={setCards} onPoint={setPointed} />
        ) : (
          <EmptyState title={messages.whereToSearch}>{messages.whereToSearchHint}</EmptyState>
        )}
      </div>
      {withMap && query ? (
        <div className="search__map">
          <Suspense fallback={null}>
            <ResultsMap
              center={query}
              places={cards}
              activeId={pointed}
              label={messages.resultsMap}
              onOpen={(id) => {
                const slug = cards.find((c) => c.id === id)?.slug;
                if (slug) {
                  navigate(`/p/${encodeURIComponent(slug)}`);
                }
              }}
            />
          </Suspense>
        </div>
      ) : null}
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
