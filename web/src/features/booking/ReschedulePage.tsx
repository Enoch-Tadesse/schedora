import { useCallback, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router-dom";

import { useTopMessage } from "../../app/contexts";
import { bookingApi, type Booking, type RescheduleBookingRequest } from "../../lib/bookingApi";
import { fillMessage, messages } from "../../lib/messages";
import { BookingGate } from "./BookingGate";
import { bookingBlock } from "./bookingText";
import { CancelModal } from "./CancelModal";
import { RANGE_DAYS } from "./choices";
import { useProviderPage } from "./queries";
import { RescheduleForm } from "./RescheduleForm";
import { useLeaveWhenFixed } from "./useLeaveWhenFixed";

function Reschedule({ booking: b }: { booking: Booking }) {
  const detail = `/bookings/${encodeURIComponent(b.id)}`;
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const [cancelling, setCancelling] = useState(false);
  const block = bookingBlock(b);
  useLeaveWhenFixed(block === "status", detail);
  // The business may have stopped taking bookings: then its staff list is
  // missing and only the current staff member is offered.
  const page = useProviderPage(b.provider.slug);
  const eligible = page.data?.services.find((s) => s.id === b.service.id)?.eligible_staff_ids ?? [];
  const others = (page.data?.staff ?? []).filter((s) => s.id !== b.staff.id && eligible.includes(s.id));
  const staff = [
    { value: b.staff.id, label: fillMessage(messages.staffNow, { name: b.staff.display_name }) },
    ...others.map((s) => ({ value: s.id, label: s.display_name })),
    ...(others.length > 0 ? [{ value: "", label: messages.anyStaff }] : []),
  ];
  const send = useCallback(
    (body: RescheduleBookingRequest, key: string) => bookingApi.reschedule(b.id, body, key),
    [b.id],
  );
  const optionIds = b.snapshot.options.map((o) => o.id);

  if (block === "status") {
    return null;
  }
  return (
    <article className="page">
      <header className="page__header">
        <h1>{messages.rescheduleTitle}</h1>
        <p>
          <Link to={detail}>
            {b.service.name}, {b.provider.name}
          </Link>
        </p>
      </header>
      <RescheduleForm
        key={b.version}
        booking={{
          version: b.version,
          start: b.appointment.start,
          cutoffAt: b.policy.cancellation_cutoff_at,
          left: b.policy.reschedules_left,
          zone: b.time_zone,
          attendeeName: b.attendee.display_name,
        }}
        block={block}
        staff={staff}
        currentStaffId={b.staff.id}
        slotsKey={[b.provider.id, "reschedule", b.id]}
        loadSlots={(staffId, fromDate) =>
          bookingApi.availability(b.provider.id, {
            serviceId: b.service.id,
            optionIds,
            staffId: staffId || undefined,
            fromDate,
            days: RANGE_DAYS,
          })
        }
        send={send}
        onDone={(done) => {
          queryClient.setQueryData(["booking", b.id], done);
          void queryClient.invalidateQueries({ queryKey: ["bookings"] });
          void queryClient.invalidateQueries({ queryKey: ["availability"] });
          showMessage(messages.rescheduled);
          navigate(detail, { replace: true });
        }}
        onRefresh={() => void queryClient.invalidateQueries({ queryKey: ["booking", b.id] })}
        onCancelInstead={() => setCancelling(true)}
      />
      {cancelling ? <CancelModal booking={b} onClose={() => setCancelling(false)} /> : null}
    </article>
  );
}

/** CUS-03 Reschedule. */
export default function ReschedulePage() {
  const { bookingId = "" } = useParams();
  return <BookingGate bookingId={bookingId}>{(b) => <Reschedule booking={b} />}</BookingGate>;
}
