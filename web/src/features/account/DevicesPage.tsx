import { useState } from "react";
import { Link, Navigate, useNavigate } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";

import { Badge } from "@/components/ui/badge";
import { Notice } from "../../components/Notice";
import { Button } from "../../components/Button";
import { ApiError, authApi, type Session } from "../../lib/api";
import { formatDateTime } from "../../lib/format";
import { forgetDevice } from "../../lib/push";
import { ME_QUERY_KEY, useMe } from "../auth/useAuth";

export interface DevicesPageProps {
  showNotice: (msg: string) => void;
}

export function DevicesPage({ showNotice }: DevicesPageProps) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { data: user, isLoading: userLoading } = useMe();

  const [extraSessions, setExtraSessions] = useState<Session[]>([]);
  const [extraCursor, setExtraCursor] = useState<string | null>(null);
  const [loadingMore, setLoadingMore] = useState(false);
  const [revokingId, setRevokingId] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const sessionsQuery = useQuery({
    queryKey: ["me", "sessions"],
    queryFn: () => authApi.listSessions(),
    enabled: Boolean(user),
    retry: false,
  });

  if (!userLoading && !user) {
    return <Navigate to="/sign-in?return_to=%2Faccount%2Fdevices" replace />;
  }

  const baseItems = sessionsQuery.data?.items ?? [];
  const allItems = [...baseItems, ...extraSessions];
  const nextCursor = extraSessions.length > 0 ? extraCursor : (sessionsQuery.data?.next_cursor ?? null);

  const handleLoadMore = async () => {
    if (!nextCursor) return;
    setLoadingMore(true);
    setActionError(null);
    try {
      const page = await authApi.listSessions(nextCursor);
      setExtraSessions((prev) => [...prev, ...page.items]);
      setExtraCursor(page.next_cursor);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "Could not load more devices.");
    } finally {
      setLoadingMore(false);
    }
  };

  const handleRevoke = async (session: Session) => {
    setRevokingId(session.id);
    setActionError(null);
    try {
      await authApi.revokeSession(session.id);
      if (session.current) {
        // The server has ended this browser's pushes with the session.
        await forgetDevice().catch(() => undefined);
        queryClient.setQueryData(ME_QUERY_KEY, null);
        queryClient.removeQueries({ queryKey: ["me", "sessions"] });
        showNotice("Signed out");
        navigate("/", { replace: true });
        return;
      }
      setExtraSessions((prev) => prev.filter((item) => item.id !== session.id));
      await queryClient.invalidateQueries({ queryKey: ["me", "sessions"] });
      showNotice("Device signed out");
    } catch (err) {
      if (err instanceof ApiError) {
        setActionError(err.message);
      } else {
        setActionError("Could not sign out device.");
      }
    } finally {
      setRevokingId(null);
    }
  };

  return (
    <div className="page page--narrow">
      <header className="page__header">
        <Link className="small" to="/account">
          Back to account
        </Link>
        <h1>Signed-in devices</h1>
      </header>

      {userLoading || sessionsQuery.isLoading ? <p className="muted" role="status">
          Loading devices...
        </p> : null}

      {sessionsQuery.isError ? (
        <Notice tone="danger" role="alert">
          <p>Could not load signed-in devices.</p>
          <Button variant="secondary" className="mt-2" onClick={() => void sessionsQuery.refetch()}>
            Retry
          </Button>
        </Notice>
      ) : null}

      {actionError ? (
        <Notice tone="danger" role="alert">
          {actionError}
        </Notice>
      ) : null}

      {allItems.length > 0 ? (
        <ul className="list card">
          {allItems.map((session) => (
            <li key={session.id} className="list__row">
              <div className="list__main">
                <div className="cluster">
                  <strong>{session.device_label}</strong>
                  {session.current ? <Badge variant="success">This device</Badge> : null}
                </div>
                <div className="small muted">
                  Last used {formatDateTime(session.last_used_at)}
                  <br />
                  Network {session.ip_prefix}
                </div>
              </div>
              <Button
                variant="secondary"
                disabled={revokingId === session.id}
                onClick={() => void handleRevoke(session)}
              >
                Sign out
              </Button>
            </li>
          ))}
        </ul>
      ) : !sessionsQuery.isLoading && !sessionsQuery.isError ? (
        <p className="muted">No active sessions.</p>
      ) : null}

      {nextCursor ? (
        <Button variant="quiet" disabled={loadingMore} onClick={() => void handleLoadMore()}>
          {loadingMore ? "Loading..." : "Load more"}
        </Button>
      ) : null}
    </div>
  );
}
