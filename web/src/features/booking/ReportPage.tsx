import { useCallback, useEffect, useState } from "react";
import { useParams } from "react-router-dom";

import { Notice } from "../../components/Notice";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { caseApi, type Booking } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { BookingGate } from "./BookingGate";
import { canReport } from "./bookingText";
import { CaseForm } from "./CaseForm";
import { finalOutcome, useCaseExit } from "./useCase";

/** Why this appointment can't be reported now. */
function blocked(b: Booking, now: number): string | null {
  if (canReport(b, now)) {
    return null;
  }
  if (b.open_report) {
    return messages.reportExists;
  }
  if (b.status !== "confirmed" && b.status !== "completed") {
    return messages.cannotChange;
  }
  return now < Date.parse(b.appointment.start) ? messages.reportTooEarly : messages.reportOver;
}

function Report({ booking: b }: { booking: Booking }) {
  const { exit, refresh } = useCaseExit(b.id);
  // Decided when the page opens; after that the server judges.
  const [block] = useState(() => blocked(b, Date.now()));
  useEffect(() => {
    if (block) {
      exit(block);
    }
  }, [block, exit]);
  const send = useCallback(
    async (key: string, description: string, files: string[]) => {
      try {
        return await caseApi.report(b.id, { description, attachment_ids: files }, key);
      } catch (error) {
        const final = finalOutcome(error, {
          REPORT_WINDOW_CLOSED: messages.reportOver,
          REPORT_EXISTS: messages.reportExists,
          INVALID_TRANSITION: messages.cannotChange,
        });
        if (final) {
          exit(final);
        }
        throw error;
      }
    },
    [b.id, exit],
  );
  const action = useIdempotentAction(send);
  if (block) {
    return null;
  }
  return (
    <article className="page page--narrow">
      <header className="page__header">
        <h1>{messages.reportProblem}</h1>
        <p>
          {b.service.name}, {b.provider.name}
        </p>
      </header>
      <Notice tone="info">{messages.reportNote}</Notice>
      <CaseForm
        label={messages.reportDescription}
        textField="description"
        action={action}
        onSend={() => exit(messages.reportSent)}
        onRefresh={refresh}
        onLeave={() => exit()}
      />
    </article>
  );
}

/** CUS-07 Report a problem with this appointment. */
export default function ReportPage() {
  const { bookingId = "" } = useParams();
  return <BookingGate bookingId={bookingId}>{(b) => <Report booking={b} />}</BookingGate>;
}
