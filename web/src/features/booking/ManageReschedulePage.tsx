import { useCallback, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router-dom";

import { manageApi, type ManagedBooking, type RescheduleBookingRequest } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { RANGE_DAYS } from "./choices";
import { managedBlock, manageKey, managePath, type ManageState } from "./manage";
import { ManageCancel, ManageGate } from "./ManageGate";
import { RescheduleForm } from "./RescheduleForm";
import { useLeaveWhenFixed } from "./useLeaveWhenFixed";

const CURRENT = "current";

function Reschedule({ token, booking: b }: { token: string; booking: ManagedBooking }) {
  const back = managePath(token);
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [cancelling, setCancelling] = useState(false);
  const block = managedBlock(b);
  useLeaveWhenFixed(block === "status", back);
  const send = useCallback(
    (body: RescheduleBookingRequest, key: string) => manageApi.reschedule(token, body, key),
    [token],
  );
  const finish = ({ new_manage_url: url = "", ...moved }: ManagedBooking) => {
    const next = decodeURIComponent(url.slice(url.lastIndexOf("/") + 1));
    queryClient.setQueryData(manageKey(next), moved);
    navigate(managePath(next), { replace: true, state: { newLink: url } satisfies ManageState });
    // Back must not lead to a booking the used link can no longer change.
    queryClient.removeQueries({ queryKey: manageKey(token) });
  };

  if (block === "status") {
    return null;
  }
  return (
    <article className="page">
      <header className="page__header">
        <h1>{messages.rescheduleTitle}</h1>
        <p>
          <Link to={back}>
            {b.service_name}, {b.provider_name}
          </Link>
        </p>
      </header>
      <RescheduleForm
        key={b.version}
        booking={{
          version: b.version,
          start: b.appointment.start,
          cutoffAt: b.cancellation_cutoff_at,
          left: b.reschedules_left,
          zone: b.time_zone,
          attendeeName: b.attendee_first_name,
        }}
        block={block}
        staff={[
          { value: CURRENT, label: messages.sameStaff },
          { value: "", label: messages.anyStaff },
        ]}
        slotsKey={["manage", token]}
        loadSlots={(staff, fromDate) =>
          manageApi.availability(token, staff === CURRENT ? CURRENT : "any", fromDate, RANGE_DAYS)
        }
        send={send}
        onDone={finish}
        onRefresh={() => void queryClient.invalidateQueries({ queryKey: manageKey(token) })}
        onCancelInstead={() => setCancelling(true)}
      />
      {cancelling ? <ManageCancel token={token} booking={b} onClose={() => setCancelling(false)} /> : null}
    </article>
  );
}

/** MNG-02 Reschedule (link). */
export default function ManageReschedulePage() {
  const { token = "" } = useParams();
  return <ManageGate token={token}>{(b) => <Reschedule token={token} booking={b} />}</ManageGate>;
}
