import { useCallback, useState, type FormEvent } from "react";

import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { Field, TextAreaField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { useNow } from "../../hooks/useNow";
import { deskApi, type Booking, type LateOutcomeRequest, type ProviderBooking } from "../../lib/bookingApi";
import { formatTime } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { rewordError } from "../../lib/outcomes";
import { addDays, localDate } from "../booking/choices";
import { zonedInstant } from "./calendar";
import { earliestEnd, missedConsequences } from "./dayWindows";
import { fieldText } from "./useWrite";

/** The first time after the start that a clock shows this; a booking may run past midnight. */
function endAt(b: Booking, time: string): number {
  const date = localDate(new Date(b.appointment.start), b.time_zone);
  const at = zonedInstant(date, time, b.time_zone);
  return at > Date.parse(b.appointment.start) ? at : zonedInstant(addDays(date, 1), time, b.time_zone);
}

/** PRV-15 Late arrival outcome. */
export function LateOutcomeModal({
  data,
  onDone,
  onStale,
  onClose,
}: {
  data: ProviderBooking;
  onDone: (booking: Booking) => void;
  onStale: () => void;
  onClose: () => void;
}) {
  const b = data.booking;
  const zone = b.time_zone;
  const now = useNow();
  const [outcome, setOutcome] = useState<LateOutcomeRequest["outcome"]>("shortened");
  const [time, setTime] = useState("");
  const [reason, setReason] = useState("");
  const [problems, setProblems] = useState<Record<string, string>>({});
  const range = fillMessage(messages.newEndRange, {
    from: formatTime(earliestEnd(now), zone),
    to: formatTime(b.appointment.end, zone),
  });
  const send = useCallback(
    async (key: string, body: LateOutcomeRequest) => {
      try {
        return await deskApi.lateOutcome(b, body, key);
      } catch (error) {
        throw rewordError(error, {
          INVALID_TRANSITION: messages.alreadyChanged,
          REPORT_OPEN: messages.reportOpenDesk,
          WINDOW_CLOSED: messages.windowLate,
        });
      }
    },
    [b],
  );
  const action = useIdempotentAction(send);
  const errorOf = (field: string) => problems[field] ?? fieldText(action.failure?.fields?.[field]);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const found: Record<string, string> = {};
    const end = time ? endAt(b, time) : null;
    if (outcome === "shortened") {
      if (end === null) {
        found["new_end"] = "Required";
      } else if (end < earliestEnd(Date.now()) || end > Date.parse(b.appointment.end)) {
        found["new_end"] = range;
      }
    }
    if (reason.trim() === "") {
      found["reason"] = "Required";
    }
    setProblems(found);
    if (Object.keys(found).length > 0) {
      return;
    }
    const done = await action.run({
      expected_version: b.version,
      outcome,
      reason: reason.trim(),
      ...(outcome === "shortened" && end !== null ? { new_end: new Date(end).toISOString() } : {}),
    });
    if (done) {
      onDone(done);
    }
  };

  const choice = (value: LateOutcomeRequest["outcome"], label: string, note: string) => (
    <label className="choice">
      <input type="radio" name="late-outcome" checked={outcome === value} onChange={() => setOutcome(value)} />
      <span className="choice__text">
        <strong>{label}</strong>
        <span className="small muted">{note}</span>
      </span>
    </label>
  );

  return (
    <Modal title={messages.lateOutcome} onClose={onClose}>
      <form className="stack" noValidate onSubmit={(e) => void submit(e)}>
        {b.arrived_at ? (
          <dl className="facts">
            <dt>{messages.arrived}</dt>
            <dd>{formatTime(b.arrived_at, zone)}</dd>
          </dl>
        ) : null}
        <fieldset className="choices">
          <legend className="visually-hidden">{messages.lateOutcome}</legend>
          {choice("shortened", messages.shorten, messages.priceStays)}
          {choice("no_show", messages.markMissed, missedConsequences(data))}
        </fieldset>
        {outcome === "shortened" ? (
          <Field
            label={messages.newEnd}
            type="time"
            hint={range}
            value={time}
            error={errorOf("new_end")}
            onChange={(e) => setTime(e.target.value)}
          />
        ) : null}
        <TextAreaField
          label={messages.declineReason}
          maxLength={500}
          value={reason}
          error={errorOf("reason")}
          onChange={(e) => setReason(e.target.value)}
        />
        <ActionError failure={action.failure} retryIn={action.retryIn} onRefresh={onStale} />
        <div className="cluster">
          <Button
            type="submit"
            variant={outcome === "no_show" ? "danger" : "primary"}
            loading={action.pending}
            disabled={!action.canRun}
          >
            {outcome === "no_show" ? messages.markMissed : messages.save}
          </Button>
          <Button variant="secondary" onClick={onClose}>
            {messages.close}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
