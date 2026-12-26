import { useCallback, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";

import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { SelectField } from "../../components/Field";
import { Notice } from "../../components/Notice";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { ApiError } from "../../lib/api";
import type { Availability, RescheduleBookingRequest } from "../../lib/bookingApi";
import { formatDateTime } from "../../lib/format";
import { isRetryable } from "../../lib/idempotency";
import { fillMessage, messages } from "../../lib/messages";
import { rewordError } from "../../lib/outcomes";
import { blockTexts, reschedulesText, type RescheduleBlock } from "./bookingText";
import { timing } from "./outcome";
import { SlotPicker } from "./SlotPicker";
import { useSlots, type Slot } from "./useSlots";

/** An option of the staff choice; "" stands for anyone. */
export interface StaffChoice {
  value: string;
  label: string;
}

export interface RescheduleFormProps<T> {
  booking: { version: number; start: string; cutoffAt: string; left: number; zone: string; attendeeName: string };
  block: RescheduleBlock | null;
  /** The current staff member comes first and is chosen at the start. */
  staff: StaffChoice[];
  /** The current staff member's ID, where the viewer may know it. */
  currentStaffId?: string;
  slotsKey: readonly unknown[];
  loadSlots: (staff: string, fromDate: string) => Promise<Availability>;
  send: (body: RescheduleBookingRequest, idempotencyKey: string) => Promise<T>;
  onDone: (result: T) => void;
  onRefresh: () => void;
  onCancelInstead: () => void;
}

interface Extra {
  otherBooking?: string;
  cancelInstead?: boolean;
}

/** CUS-03 and MNG-02: a new time for a confirmed booking in one step. */
export function RescheduleForm<T>(props: RescheduleFormProps<T>) {
  const { booking: b, staff, currentStaffId, slotsKey, loadSlots, send, onDone, onRefresh, onCancelInstead } = props;
  const queryClient = useQueryClient();
  const [staffValue, setStaffValue] = useState(staff[0]?.value ?? "");
  const [picked, setPicked] = useState<Slot | null>(null);
  // A request whose answer never came. It may have moved the booking, so only
  // the same request again can tell.
  const [unanswered, setUnanswered] = useState<RescheduleBookingRequest | null>(null);
  const [extra, setExtra] = useState<Extra>({});
  const slots = useSlots({
    queryKey: ["availability", ...slotsKey, staffValue],
    load: (fromDate) => loadSlots(staffValue, fromDate),
    zone: b.zone,
    start: picked?.start ?? "",
    around: b.start,
  });
  // Who is free may have changed since the time was picked.
  const slot = slots.days.flatMap((d) => d.slots).find((s) => slots.same(s.start)) ?? picked;

  const attempt = useCallback(
    async (key: string, body: RescheduleBookingRequest) => {
      try {
        return await send(body, key);
      } catch (error) {
        setUnanswered(isRetryable(error) ? body : null);
        if (error instanceof ApiError) {
          const other = error.details?.["booking_id"];
          setExtra({
            otherBooking: error.code === "ATTENDEE_OVERLAP" && typeof other === "string" ? other : undefined,
            cancelInstead: error.code === "RESCHEDULE_LIMIT_REACHED" || error.code === "RESCHEDULE_CUTOFF_PASSED",
          });
          if (error.code in timing) {
            void queryClient.invalidateQueries({ queryKey: ["availability"] });
          }
        }
        throw rewordError(error, {
          ...timing,
          ATTENDEE_OVERLAP: fillMessage(messages.attendeeOverlap, { attendee: b.attendeeName }),
          INVALID_TRANSITION: messages.cannotChange,
          RESCHEDULE_LIMIT_REACHED: messages.rescheduleLimit,
          RESCHEDULE_CUTOFF_PASSED: messages.rescheduleCutoff,
        });
      }
    },
    [send, queryClient, b.attendeeName],
  );
  const action = useIdempotentAction(attempt);
  const { reset } = action;
  // Another choice is another request; the booking's version keeps an earlier
  // one that did arrive from being applied twice.
  const choose = (apply: () => void) => {
    apply();
    setExtra({});
    setUnanswered(null);
    reset();
  };

  if (props.block) {
    return (
      <Notice
        tone="warning"
        action={
          <Button variant="secondary" onClick={onCancelInstead}>
            {messages.cancelInstead}
          </Button>
        }
      >
        {blockTexts[props.block]}
      </Notice>
    );
  }

  const confirm = async () => {
    if (!slot) {
      return;
    }
    setExtra({});
    // Anyone: stay with the current staff member when they are free.
    const free = slot.staff_ids;
    const chosen = staffValue || (currentStaffId && free.includes(currentStaffId) ? currentStaffId : free[0]);
    const body = { expected_version: b.version, start: slot.start };
    const done = await action.run(
      unanswered ?? (chosen && chosen !== staff[0]?.value ? { ...body, staff_id: chosen } : body),
    );
    if (done) {
      onDone(done);
    }
  };
  const ready = slot !== null && (unanswered !== null || !slots.taken);

  return (
    <div className="stack">
      <dl className="facts card">
        <dt>{messages.currentTime}</dt>
        <dd>{formatDateTime(b.start, b.zone)}</dd>
      </dl>
      <p className="small muted">
        {reschedulesText(b.left)}{" "}
        {fillMessage(messages.rescheduleUntil, { time: formatDateTime(b.cutoffAt, b.zone) })}
      </p>
      <SelectField label="Staff" value={staffValue} onChange={(e) => choose(() => setStaffValue(e.target.value))}>
        {staff.map((s) => (
          <option key={s.value} value={s.value}>
            {s.label}
          </option>
        ))}
      </SelectField>
      <SlotPicker slots={slots} onPick={(s) => choose(() => setPicked(s))} />
      {slots.taken && !unanswered && !action.failure ? (
        <Notice tone="warning" role="alert">
          {messages.timeJustTaken}
        </Notice>
      ) : null}
      <ActionError failure={action.failure} retryIn={action.retryIn} onRefresh={onRefresh} />
      {extra.otherBooking ? (
        <p>
          <Link to={`/bookings/${encodeURIComponent(extra.otherBooking)}`}>{messages.viewThatBooking}</Link>
        </p>
      ) : null}
      {extra.cancelInstead ? (
        <div>
          <Button variant="secondary" onClick={onCancelInstead}>
            {messages.cancelInstead}
          </Button>
        </div>
      ) : null}
      <div className="flow-foot">
        <p aria-live="polite">{ready ? formatDateTime(slot.start, b.zone) : null}</p>
        <Button loading={action.pending} disabled={!ready || !action.canRun} onClick={() => void confirm()}>
          {messages.confirmNewTime}
        </Button>
      </div>
    </div>
  );
}
