import type { ReactNode } from "react";
import type { UseQueryResult } from "@tanstack/react-query";

import { useConnectivity } from "../app/contexts";
import { describeReadError } from "../lib/outcomes";
import { Notice } from "./Notice";
import { Skeleton } from "./Skeleton";
import { NotFoundPage, ServerErrorPage, UpdateRequiredPage } from "./StatusPages";

export interface QueryViewProps<T> {
  query: UseQueryResult<T, unknown>;
  children: (data: T) => ReactNode;
  /** Placeholder for the content region on first load. */
  loading?: ReactNode;
  /** Where GLB-06's "Go home" leads for this area. */
  home?: string;
}

/**
 * Renders a page's data read with the shared outcomes (UFS §2.2, §2.3):
 * skeleton on first load, GLB-06 for 404, GLB-07 for 5xx, GLB-05 for 426,
 * and cached data under the offline banner when the network is gone.
 */
export function QueryView<T>({ query, children, loading, home }: QueryViewProps<T>) {
  const { online } = useConnectivity();

  if (query.data !== undefined) {
    // Keep showing the last loaded data, offline or while a refetch fails.
    return <>{children(query.data)}</>;
  }

  if (query.isPending && !query.isError) {
    if (!online) {
      return null;
    }
    return <>{loading ?? <Skeleton />}</>;
  }

  const view = describeReadError(query.error);
  switch (view.view) {
    case "not-found":
      return <NotFoundPage home={home} />;
    case "update-required":
      return <UpdateRequiredPage />;
    case "server-error":
      return (
        <ServerErrorPage
          requestId={view.requestId}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      );
    case "offline":
    case "redirecting":
      // The offline banner (GLB-03) or the sign-in redirect explains what happened.
      return null;
    case "inline":
      return (
        <Notice tone="warning" role="alert">
          {view.message}
        </Notice>
      );
  }
}
