import { useCallback, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";

import { ButtonLink } from "../../components/Button";
import { QueryView } from "../../components/QueryView";
import { ApiError } from "../../lib/api";
import { manageApi, type ManagedBooking } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { useMe } from "../auth/useAuth";
import { CancelDialog } from "./CancelModal";
import { isActive, manageKey } from "./manage";

/** MNG-04 Link expired. */
function LinkExpired({ unknown }: { unknown: boolean }) {
  const me = useMe();
  return (
    <section className="status-page" aria-labelledby="status-title">
      <div className="status-page__mark" data-tone="calm" aria-hidden="true" />
      <h1 id="status-title">{unknown ? messages.linkInvalid : messages.linkExpired}</h1>
      {me.data ? (
        <ButtonLink to="/bookings">{messages.myBookings}</ButtonLink>
      ) : (
        <>
          <p className="muted">{messages.linkExpiredHint}</p>
          <ButtonLink to={`/sign-in?return_to=${encodeURIComponent("/bookings")}`}>{messages.signIn}</ButtonLink>
        </>
      )}
    </section>
  );
}

interface ManageGateProps {
  token: string;
  /**
   * Keeps an open form when a reload finds the link used up. The form's own
   * request may have done that, and only sending it again brings the new link.
   */
  keepOpen?: boolean;
  children: (b: ManagedBooking) => ReactNode;
}

export function ManageGate({ token, keepOpen = false, children }: ManageGateProps) {
  const query = useQuery({
    queryKey: manageKey(token),
    queryFn: () => manageApi.get(token),
    // An action uses the link up. Its answer stays on screen: asking again
    // would only say that the link has expired.
    staleTime: Infinity,
    refetchOnWindowFocus: (q) => (isActive(q.state.data) ? "always" : false),
    refetchOnReconnect: (q) => isActive(q.state.data),
  });
  const status = query.error instanceof ApiError ? query.error.status : 0;
  if ((status === 404 || status === 410) && !(keepOpen && query.data)) {
    return <LinkExpired unknown={status === 404} />;
  }
  return <QueryView query={query}>{children}</QueryView>;
}

/** MNG-03 Cancel (link). */
export function ManageCancel({ token, booking: b, onClose }: { token: string; booking: ManagedBooking; onClose: () => void }) {
  const queryClient = useQueryClient();
  const cancel = useCallback(
    (acknowledged: boolean, _reason: string, key: string) =>
      manageApi.cancel(token, { expected_version: b.version, acknowledge_consequence: acknowledged }, key),
    [token, b.version],
  );
  return (
    <CancelDialog
      booking={b}
      previewKey={manageKey(token)}
      preview={() => manageApi.cancellationPreview(token)}
      cancel={cancel}
      onDone={(done) => queryClient.setQueryData(manageKey(token), done)}
      onRefresh={() => void queryClient.invalidateQueries({ queryKey: manageKey(token) })}
      onClose={onClose}
    />
  );
}
