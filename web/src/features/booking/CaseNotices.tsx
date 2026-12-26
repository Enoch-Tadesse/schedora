import { useQuery } from "@tanstack/react-query";

import { ButtonLink } from "../../components/Button";
import { Notice } from "../../components/Notice";
import { useNow } from "../../hooks/useNow";
import { caseApi, type Booking } from "../../lib/bookingApi";
import { formatDateTime } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { timeLeft } from "./bookingText";

const decisions: Record<string, string> = {
  completed: messages.decidedCompleted,
  provider_no_show: messages.decidedProviderNoShow,
  upheld_no_show: messages.decidedUpheld,
  penalty_removed: messages.decidedPenaltyRemoved,
};

function Penalty({ booking: b, until }: { booking: Booking; until: string }) {
  const now = useNow();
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

const endedStatuses: ReadonlyArray<Booking["status"]> = ["completed", "no_show", "provider_no_show", "cancelled"];

/** The penalty of a booking, or what became of the dispute about it. */
function PenaltyOrDispute({ booking: b }: { booking: Booking }) {
  // A dispute the customer won leaves no penalty behind, so the decision is looked up.
  const disputes = useQuery({
    queryKey: ["booking", b.id, "disputes", b.version],
    queryFn: () => caseApi.disputes(b.id),
    enabled: !b.open_dispute && endedStatuses.includes(b.status),
  });
  if (b.open_dispute) {
    return (
      <Notice tone="info">
        <strong>{messages.disputeOpen}</strong>
        <p>{messages.disputeOpenHint}</p>
      </Notice>
    );
  }
  const decided = disputes.data?.items.find((d) => d.status === "resolved");
  if (decided) {
    return (
      <Notice tone="info">
        <strong>{messages.disputeDecided}</strong>
        {decided.outcome ? <p>{decisions[decided.outcome]}</p> : null}
        {decided.resolution_note ? <p className="prewrap">{decided.resolution_note}</p> : null}
      </Notice>
    );
  }
  return b.dispute_until ? <Penalty booking={b} until={b.dispute_until} /> : null;
}

/** The open report about the business, or what was decided about it. */
function Report({ booking: b }: { booking: Booking }) {
  const now = useNow();
  const reports = useQuery({
    queryKey: ["booking", b.id, "reports", b.version],
    queryFn: () => caseApi.reports(b.id),
    enabled: !b.open_report && Date.parse(b.appointment.start) <= now,
  });
  if (b.open_report) {
    return (
      <Notice tone="info">
        <strong>{messages.reportOpen}</strong>
        <p>{messages.reportOpenHint}</p>
      </Notice>
    );
  }
  const decided = reports.data?.items.find((r) => r.status !== "open");
  return decided ? (
    <Notice tone="info">
      <strong>{messages.reportDecided}</strong>
      <p>{decided.status === "upheld" ? messages.reportDecidedUpheld : messages.reportDecidedRejected}</p>
      {decided.resolution_note ? <p className="prewrap">{decided.resolution_note}</p> : null}
    </Notice>
  ) : null;
}

/** The penalty, dispute and report states of CUS-02. */
export function CaseNotices({ booking: b }: { booking: Booking }) {
  return (
    <>
      <PenaltyOrDispute booking={b} />
      <Report booking={b} />
    </>
  );
}
