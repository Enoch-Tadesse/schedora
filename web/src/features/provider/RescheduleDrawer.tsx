import { useCallback, useState, type FormEvent } from "react";

import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { Field, SelectField, TextAreaField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { ApiError } from "../../lib/api";
import { deskApi, type Booking, type RescheduleProviderBookingRequest } from "../../lib/bookingApi";
import { formatDateTime } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { rewordError } from "../../lib/outcomes";
import { staffForAll } from "../../lib/visit";
import { localDate } from "../booking/choices";
import { useServices, useStaff } from "./business";
import { localTime, zonedInstant } from "./calendar";
import { fieldText } from "./useWrite";

/** PRV-14 Reschedule booking: the desk types the new time, as in PRV-06, since it may be after hours. */
export function RescheduleDrawer({
  booking: b,
  onDone,
  onStale,
  onClose,
}: {
  booking: Booking;
  onDone: () => void;
  onStale: () => void;
  onClose: () => void;
}) {
  const zone = b.time_zone;
  const services = useServices(b.provider.id);
  const team = useStaff(b.provider.id);
  const eligible = staffForAll(services.data, [b.service.id, ...(b.service.added_ids ?? [])]);
  const others = (team.data ?? []).filter((s) => s.id !== b.staff.id && eligible.includes(s.id));
  const [staffId, setStaffId] = useState(b.staff.id);
  const [date, setDate] = useState(() => localDate(new Date(b.appointment.start), zone));
  const [time, setTime] = useState(() => localTime(Date.parse(b.appointment.start), zone));
  const [reason, setReason] = useState("");
  const [afterHours, setAfterHours] = useState(false);
  const [overrideReason, setOverrideReason] = useState("");
  const [problems, setProblems] = useState<Record<string, string>>({});

  const send = useCallback(
    async (key: string, body: RescheduleProviderBookingRequest) => {
      try {
        return await deskApi.reschedule(b, body, key);
      } catch (error) {
        const code = error instanceof ApiError ? error.code : "";
        if (code === "OUTSIDE_WORKING_HOURS") {
          setAfterHours(true);
        }
        if (code === "STAFF_NOT_ELIGIBLE") {
          throw new ApiError(400, "VALIDATION_FAILED", messages.fixErrors, { fields: { staff_id: messages.staffNotEligible } });
        }
        throw rewordError(error, {
          SLOT_UNAVAILABLE: messages.timeTaken,
          ATTENDEE_OVERLAP: messages.personBusy,
          OUTSIDE_WORKING_HOURS: messages.reasonForAfterHours,
          INVALID_TRANSITION: messages.cannotChange,
        });
      }
    },
    [b],
  );
  const action = useIdempotentAction(send);
  const { reset } = action;
  const errorOf = (field: string) => problems[field] ?? fieldText(action.failure?.fields?.[field]);
  // A new time is judged again: it may be inside working hours.
  const retime = (apply: () => void) => {
    apply();
    setAfterHours(false);
    setProblems({});
    reset();
  };

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const start = date && time ? new Date(zonedInstant(date, time, zone)) : null;
    const missing: Record<string, string> = {};
    const need = (field: string, ok: boolean, text = "Required") => {
      if (!ok) {
        missing[field] = text;
      }
    };
    need("start", date !== "");
    need("time", time !== "");
    if (start && staffId === b.staff.id && start.getTime() === Date.parse(b.appointment.start)) {
      need("time", false, messages.chooseChange);
    }
    need("reason", reason.trim() !== "");
    need("override_reason", !afterHours || overrideReason.trim() !== "");
    setProblems(missing);
    if (!start || Object.keys(missing).length > 0) {
      return;
    }
    const done = await action.run({
      expected_version: b.version,
      start: start.toISOString(),
      ...(staffId === b.staff.id ? {} : { staff_id: staffId }),
      reason: reason.trim(),
      ...(afterHours ? { override_reason: overrideReason.trim() } : {}),
    });
    if (done) {
      onDone();
    }
  };

  return (
    <Modal title={messages.reschedule} variant="drawer" onClose={onClose}>
      <form className="stack" noValidate onSubmit={(e) => void submit(e)}>
        <dl className="facts">
          <dt>{messages.currentTime}</dt>
          <dd>{formatDateTime(b.appointment.start, zone)}</dd>
        </dl>
        <SelectField
          label="Staff"
          value={staffId}
          error={errorOf("staff_id")}
          onChange={(e) => retime(() => setStaffId(e.target.value))}
        >
          <option value={b.staff.id}>{fillMessage(messages.staffNow, { name: b.staff.display_name })}</option>
          {others.map((s) => (
            <option key={s.id} value={s.id}>
              {s.display_name}
            </option>
          ))}
        </SelectField>
        <div className="field-pair">
          <Field label="Date" type="date" value={date} error={errorOf("start")} onChange={(e) => retime(() => setDate(e.target.value))} />
          <Field
            label="Time"
            type="time"
            step={300}
            value={time}
            error={errorOf("time")}
            onChange={(e) => retime(() => setTime(e.target.value))}
          />
        </div>
        <TextAreaField
          label={messages.declineReason}
          maxLength={500}
          value={reason}
          error={errorOf("reason")}
          onChange={(e) => setReason(e.target.value)}
        />
        <p className="small muted">{messages.moveNote}</p>
        <ActionError failure={action.failure} retryIn={action.retryIn} onRefresh={onStale} />
        {afterHours ? (
          <TextAreaField
            label={messages.afterHoursReason}
            maxLength={300}
            value={overrideReason}
            error={errorOf("override_reason")}
            onChange={(e) => setOverrideReason(e.target.value)}
          />
        ) : null}
        <div className="cluster">
          <Button type="submit" loading={action.pending} disabled={!action.canRun}>
            {messages.moveBooking}
          </Button>
          <Button variant="secondary" onClick={onClose}>
            {messages.close}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
