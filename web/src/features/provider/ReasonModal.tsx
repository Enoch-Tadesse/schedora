import { useCallback, useState } from "react";

import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { TextAreaField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import type { Booking } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { rewordTransition } from "../../lib/outcomes";

export interface ReasonModalProps {
  title: string;
  /** What happens to the customer's money. */
  note: string;
  submitLabel: string;
  send: (reason: string, idempotencyKey: string) => Promise<Booking>;
  onDone: (booking: Booking) => void;
  /** The booking moved on: reload it. */
  onStale: () => void;
  onClose: () => void;
}

/** Ends a booking with a reason the customer reads (PRV-12, PRV-13). */
export function ReasonModal({ title, note, submitLabel, send, onDone, onStale, onClose }: ReasonModalProps) {
  const [reason, setReason] = useState("");
  const [missing, setMissing] = useState(false);
  const attempt = useCallback(
    async (key: string, why: string) => {
      try {
        return await send(why, key);
      } catch (error) {
        throw rewordTransition(error, messages.alreadyChanged);
      }
    },
    [send],
  );
  const action = useIdempotentAction(attempt);
  const submit = async () => {
    const why = reason.trim();
    setMissing(why === "");
    if (why === "") {
      return;
    }
    const done = await action.run(why);
    if (done) {
      onDone(done);
    }
  };
  return (
    <Modal title={title} onClose={onClose}>
      <TextAreaField
        label={messages.declineReason}
        maxLength={500}
        value={reason}
        error={missing && reason.trim() === "" ? "Required" : null}
        onChange={(e) => setReason(e.target.value)}
      />
      <p className="small muted">{note}</p>
      <ActionError failure={action.failure} retryIn={action.retryIn} onRefresh={onStale} />
      <div className="cluster">
        <Button variant="danger" loading={action.pending} disabled={!action.canRun} onClick={() => void submit()}>
          {submitLabel}
        </Button>
        <Button variant="secondary" onClick={onClose}>
          {messages.close}
        </Button>
      </div>
    </Modal>
  );
}
