import { useQuery } from "@tanstack/react-query";

import { ButtonLink } from "../../components/Button";
import { Notice } from "../../components/Notice";
import { useNow } from "../../hooks/useNow";
import { caseApi, type Booking } from "../../lib/bookingApi";
import { formatDateTime } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { timeLeft } from "./bookingText";

function Penalty({ booking: b, until }: { booking: Booking; until: string }) {
  const now = useNow();
  const disputes = useQuery({
    queryKey: ["booking", b.id, "disputes"],
    queryFn: () => caseApi.disputes(b.id),
    enabled: !b.open_dispute,
  });
  if (b.open_dispute) {
    return (
      <Notice tone="info">
        <strong>{messages.disputeOpen}</strong>
        <p>{messages.disputeOpenHint}</p>
      </Notice>
    );
  }
  const decided = disputes.data?.items[0];
  if (decided) {
    return (
      <Notice tone="info">
        <strong>{messages.disputeDecided}</strong>
        {decided.resolution_note ? <p className="prewrap">{decided.resolution_note}</p> : null}
      </Notice>
    );
  }
  const left = timeLeft(until, now);
  return (
    <Notice
      tone="warning"
      action={left ? <ButtonLink to={`/bookings/${encodeURIComponent(b.id)}/dispute`}>{messages.disputeThis}</ButtonLink> : undefined}
    >
      <strong>{b.status === "no_show" ? messages.missedNotice : messages.lateCancelNotice}</strong>
      <p>{left ? fillMessage(messages.disputeUntil, { time: formatDateTime(until, b.time_zone), left }) : messages.disputeOver}</p>
    </Notice>
  );
}

/** The penalty, dispute and report states of CUS-02. */
export function CaseNotices({ booking: b }: { booking: Booking }) {
  return (
    <>
      {b.dispute_until ? <Penalty booking={b} until={b.dispute_until} /> : null}
      {b.open_report ? (
        <Notice tone="info">
          <strong>{messages.reportOpen}</strong>
          <p>{messages.reportOpenHint}</p>
        </Notice>
      ) : null}
    </>
  );
}
