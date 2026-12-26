import { useCallback, useEffect, useState } from "react";
import { useParams } from "react-router-dom";

import { Icon } from "../../components/Icon";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { useNow } from "../../hooks/useNow";
import { caseApi, type Booking, type CreateDisputeRequest } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { BookingGate } from "./BookingGate";
import { timeLeft } from "./bookingText";
import { CaseForm } from "./CaseForm";
import { finalOutcome, useCaseExit } from "./useCase";

type Claim = CreateDisputeRequest["claim_type"];

const claims: Array<[Claim, string]> = [
  ["attended_served", messages.claimServed],
  ["attended_provider_absent", messages.claimNotServed],
  ["penalty_incorrect", messages.claimPenaltyWrong],
];

function Dispute({ booking: b }: { booking: Booking }) {
  const { exit, refresh } = useCaseExit(b.id);
  const now = useNow();
  // Someone who cancelled can't have attended.
  const only: Claim | null = b.status === "cancelled" ? "penalty_incorrect" : null;
  const [picked, setPicked] = useState<Claim | null>(null);
  const [missing, setMissing] = useState(false);
  const claim = only ?? picked;
  const left = b.dispute_until ? timeLeft(b.dispute_until, now) : null;
  // Decided when the page opens: a deadline that passes while writing is the server's to judge.
  const [closed] = useState(b.open_dispute || left === null);
  useEffect(() => {
    if (closed) {
      exit(b.open_dispute ? messages.disputeExists : b.dispute_until ? messages.disputeOver : messages.cannotChange);
    }
  }, [closed, b.open_dispute, b.dispute_until, exit]);

  const send = useCallback(
    async (key: string, reason: string, files: string[]) => {
      try {
        return await caseApi.dispute(b.id, { claim_type: claim ?? "penalty_incorrect", reason, attachment_ids: files }, key);
      } catch (error) {
        const final = finalOutcome(error, {
          DISPUTE_WINDOW_CLOSED: messages.disputeOver,
          DISPUTE_EXISTS: messages.disputeExists,
          INVALID_TRANSITION: messages.cannotChange,
        });
        if (final) {
          exit(final);
        }
        throw error;
      }
    },
    [b.id, claim, exit],
  );
  const action = useIdempotentAction(send);

  if (closed) {
    return null;
  }
  return (
    <article className="page page--narrow">
      <header className="page__header">
        <h1>{messages.disputeTitle}</h1>
        <p>
          {b.service.name}, {b.provider.name}
        </p>
        <p className="tabular">
          {messages.timeLeft}: <strong>{left ?? "0 minutes"}</strong>
        </p>
      </header>
      <CaseForm
        label={messages.explanation}
        textField="reason"
        dirty={picked !== null}
        check={() => {
          setMissing(claim === null);
          return claim !== null;
        }}
        action={action}
        onSend={() => exit(messages.disputeSent)}
        onRefresh={refresh}
        onLeave={() => exit()}
      >
        {only ? null : (
          <fieldset className="choices" aria-invalid={missing && claim === null ? true : undefined}>
            <legend>{messages.claimQuestion}</legend>
            {claims.map(([value, label]) => (
              <label key={value} className="choice">
                <input type="radio" name="claim" checked={claim === value} onChange={() => setPicked(value)} />
                <span className="choice__text">{label}</span>
              </label>
            ))}
            {missing && claim === null ? (
              <p className="field__error" role="alert">
                <Icon name="error" />
                <span>Required</span>
              </p>
            ) : null}
          </fieldset>
        )}
      </CaseForm>
    </article>
  );
}

/** CUS-06 Dispute. */
export default function DisputePage() {
  const { bookingId = "" } = useParams();
  return <BookingGate bookingId={bookingId}>{(b) => <Dispute booking={b} />}</BookingGate>;
}
