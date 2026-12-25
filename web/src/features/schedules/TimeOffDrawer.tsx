import { useRef, useState, type FormEvent } from "react";

import { useConnectivity } from "../../app/contexts";
import { Button } from "../../components/Button";
import { Field, SelectField, TextAreaField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { useFocusFirstError } from "../../hooks/useFocusFirstError";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { messages } from "../../lib/messages";
import type { Staff } from "../../lib/providerApi";
import { localSpan, withAllDay, type TimeOffValues } from "./timeOff";

/** PRV-20 Add time off or block; receptionists only block. */
export function TimeOffDrawer({
  staff,
  owner,
  absent,
  initial,
  onReview,
  onClose,
}: {
  staff: Staff[];
  owner: boolean;
  absent: boolean;
  initial: TimeOffValues;
  onReview: (values: TimeOffValues) => void;
  onClose: () => void;
}) {
  const [v, setValues] = useState(initial);
  const { writesDisabled } = useConnectivity();
  const [tried, setTried] = useState(0);
  const [touched, setTouched] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  useFocusFirstError(form, tried);
  useLeaveConfirmation(touched);
  const set = (patch: Partial<TimeOffValues>) => {
    setTouched(true);
    setValues((old) => ({ ...old, ...patch }));
  };

  const filled = v.startDate !== "" && v.endDate !== "" && (v.allDay || (v.startTime !== "" && v.endTime !== ""));
  const span = filled ? localSpan(v) : null;
  const problem = !span ? messages.enterTimes : span.end <= span.start ? messages.endAfterStart : undefined;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (problem) {
      setTried((n) => n + 1);
      return;
    }
    onReview(v);
  };

  return (
    <Modal title={absent ? messages.markAbsent : owner ? messages.addTimeOff : messages.addBlock} variant="drawer" onClose={onClose}>
      <form ref={form} className="stack" noValidate onSubmit={submit}>
        <SelectField label={messages.forWhom} value={v.staffId} onChange={(e) => set({ staffId: e.target.value })}>
          {absent ? null : <option value="">{messages.wholeBusiness}</option>}
          {staff.map((s) => (
            <option key={s.id} value={s.id}>
              {s.display_name}
            </option>
          ))}
        </SelectField>
        {owner ? (
          <SelectField label={messages.kind} value={v.kind} onChange={(e) => set({ kind: e.target.value as TimeOffValues["kind"] })}>
            <option value="day_off">{messages.dayOff}</option>
            <option value="leave">{messages.leave}</option>
            <option value="manual_block">{messages.manualBlock}</option>
          </SelectField>
        ) : null}
        <label className="check-row">
          <input type="checkbox" checked={v.allDay} onChange={(e) => set(withAllDay(v, e.target.checked))} />
          <span>{messages.allDay}</span>
        </label>
        <div className="field-pair">
          <Field label={v.allDay ? messages.firstDay : messages.startDay} type="date" value={v.startDate} onChange={(e) => set({ startDate: e.target.value })} />
          {v.allDay ? null : <Field label={messages.startTime} type="time" value={v.startTime} onChange={(e) => set({ startTime: e.target.value })} />}
        </div>
        <div className="field-pair">
          <Field
            label={v.allDay ? messages.lastDay : messages.endDay}
            type="date"
            value={v.endDate}
            error={tried > 0 ? problem : undefined}
            onChange={(e) => set({ endDate: e.target.value })}
          />
          {v.allDay ? null : <Field label={messages.endTime} type="time" value={v.endTime} onChange={(e) => set({ endTime: e.target.value })} />}
        </div>
        <TextAreaField label={messages.privateReason} maxLength={300} value={v.reason} onChange={(e) => set({ reason: e.target.value })} />
        <div className="cluster">
          <Button type="submit" disabled={writesDisabled}>{messages.reviewChanges}</Button>
          <Button variant="secondary" onClick={onClose}>
            {messages.close}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
