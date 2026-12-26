import { Link } from "react-router-dom";

import { Button } from "../../components/Button";
import { SelectField } from "../../components/Field";
import { Notice } from "../../components/Notice";
import { NotFoundPage } from "../../components/StatusPages";
import { ApiError } from "../../lib/api";
import { bookingApi } from "../../lib/bookingApi";
import { formatDateTime } from "../../lib/format";
import { messages } from "../../lib/messages";
import type { StepProps } from "./BookingFlowPage";
import { flowPath, RANGE_DAYS, totals, type Visit } from "./choices";
import { SlotPicker } from "./SlotPicker";
import { useFlowState } from "./useFinishFlow";
import { useSlots } from "./useSlots";

/** BKG-02 Choose staff and time. */
export function TimeStep({ page, choices, service, change, next }: StepProps & { service: Visit }) {
  const zone = page.time_zone;
  // The flow already says why the customer is back here.
  const { notice, around } = useFlowState();
  const request = {
    serviceIds: choices.serviceIds,
    optionIds: choices.optionIds,
    staffId: choices.staffId || undefined,
    days: RANGE_DAYS,
  };
  const slots = useSlots({
    queryKey: ["availability", page.id, request],
    load: (fromDate) => bookingApi.availability(page.id, { ...request, fromDate }),
    zone,
    start: choices.start,
    around,
  });

  if (slots.query.error instanceof ApiError && slots.query.error.status === 404) {
    return <NotFoundPage />;
  }

  const { taken } = slots;
  const needsTime = page.booking_mode === "approval" || service.deposit.type !== "none";
  const staff = page.staff.filter((s) => service.eligible_staff_ids.includes(s.id));

  return (
    <div className="stack">
      <p>
        <strong>{service.name}</strong>, {totals(service, choices.optionIds).minutes} min.{" "}
        <Link to={flowPath(page.slug, { ...choices, step: "service" })}>
          {page.services.length > 1 ? messages.addOrChangeServices : messages.changeOptions}
        </Link>
      </p>
      <SelectField className="sm:max-w-xs" label="Staff" value={choices.staffId} onChange={(e) => change({ staffId: e.target.value })}>
        <option value="">{messages.anyStaff}</option>
        {staff.map((s) => (
          <option key={s.id} value={s.id}>
            {s.display_name}
          </option>
        ))}
      </SelectField>
      {needsTime ? <p className="small muted">{messages.timeForConfirm}</p> : null}
      <SlotPicker slots={slots} onPick={(s) => change({ start: s.start })} />
      {taken && !notice ? (
        <Notice tone="warning" role="alert">
          {messages.timeJustTaken}
        </Notice>
      ) : null}
      <div className="flow-foot">
        <p aria-live="polite">{choices.start && !taken ? formatDateTime(choices.start, zone) : null}</p>
        <Button disabled={!choices.start || taken} onClick={() => next({ step: "review" })}>
          Continue
        </Button>
      </div>
    </div>
  );
}
