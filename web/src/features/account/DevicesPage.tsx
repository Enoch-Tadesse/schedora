import { useState } from "react";
import { Link, Navigate, useNavigate } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";

import { ApiError, authApi, type Session } from "../../lib/api";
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
    <main style={{ maxWidth: "36rem", margin: "2rem auto", padding: "0 1rem" }}>
      <p>
        <Link to="/account">Back to account</Link>
      </p>
      <h1>Signed-in devices</h1>

      {userLoading || sessionsQuery.isLoading ? <p>Loading devices...</p> : null}

      {sessionsQuery.isError ? (
        <div role="alert">
          <p>Could not load signed-in devices.</p>
          <button type="button" onClick={() => void sessionsQuery.refetch()}>
            Retry
          </button>
        </div>
      ) : null}

      {actionError ? <p role="alert">{actionError}</p> : null}

      {allItems.length > 0 ? (
        <ul style={{ listStyle: "none", padding: 0, display: "grid", gap: "0.75rem" }}>
          {allItems.map((session) => (
            <li
              key={session.id}
              style={{
                border: "1px solid #e5e7eb",
                padding: "0.75rem",
                borderRadius: "0.375rem",
                display: "flex",
                justifyContent: "space-between",
                alignItems: "center",
                gap: "0.75rem",
              }}
            >
              <div>
                <div>
                  <strong>{session.device_label}</strong>
                  {session.current ? <span> · This device</span> : null}
                </div>
                <div style={{ fontSize: "0.875rem" }}>
                  Network: {session.ip_prefix} · Last used:{" "}
                  {new Date(session.last_used_at).toLocaleString()}
                </div>
              </div>
              <button
                type="button"
                disabled={revokingId === session.id}
                onClick={() => void handleRevoke(session)}
              >
                Sign out
              </button>
            </li>
          ))}
        </ul>
      ) : !sessionsQuery.isLoading && !sessionsQuery.isError ? (
        <p>No active sessions.</p>
      ) : null}

      {nextCursor ? (
        <button type="button" disabled={loadingMore} onClick={() => void handleLoadMore()}>
          {loadingMore ? "Loading..." : "Load more"}
        </button>
      ) : null}
    </main>
  );
}
