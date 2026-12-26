import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";

import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { Modal } from "../../components/Modal";
import { Skeleton } from "../../components/Skeleton";
import { deskApi } from "../../lib/bookingApi";
import { fillMessage, messages } from "../../lib/messages";
import { describeWriteError } from "../../lib/outcomes";

function Countdown({ until }: { until: string }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const left = Math.max(0, Math.ceil((Date.parse(until) - now) / 1000));
  if (left === 0) {
    return <p role="status">{messages.claimCodeExpired}</p>;
  }
  const time = `${Math.floor(left / 60)}:${String(left % 60).padStart(2, "0")}`;
  return <p className="tabular muted">{fillMessage(messages.claimCodeExpires, { time })}</p>;
}

/** PRV-07 Claim code: opening it issues a code, which replaces earlier ones. */
export function ClaimCodeModal({ providerId, attendeeId, onClose }: { providerId: string; attendeeId: string; onClose: () => void }) {
  // Issued once per opening and never cached or repeated behind the screen.
  const query = useQuery({
    queryKey: ["provider", providerId, "claim-code", attendeeId],
    queryFn: () => deskApi.claimCode(providerId, attendeeId),
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
    refetchOnReconnect: false,
    refetchOnWindowFocus: false,
  });
  return (
    <Modal title={messages.claimCode} onClose={onClose}>
      {query.isPending ? <Skeleton rows={1} /> : null}
      <ActionError failure={query.isError ? { ...describeWriteError(query.error), refresh: false } : null} />
      {query.data && !query.isError ? (
        <>
          <p className="claim-code tabular">{query.data.code}</p>
          <Countdown key={query.data.expires_at} until={query.data.expires_at} />
          <p>{messages.claimCodeHint}</p>
        </>
      ) : null}
      <div className="cluster">
        <Button onClick={onClose}>{messages.done}</Button>
        <Button variant="secondary" loading={query.isFetching} onClick={() => void query.refetch()}>
          {messages.newCode}
        </Button>
      </div>
    </Modal>
  );
}
