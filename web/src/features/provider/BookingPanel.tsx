import { useCallback, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";

import { Badge } from "@/components/ui/badge";
import { useConnectivity, useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button, ButtonAnchor } from "../../components/Button";
import { Modal } from "../../components/Modal";
import { Notice } from "../../components/Notice";
import { Skeleton } from "../../components/Skeleton";
import { deskApi, type Booking, type ProviderBooking } from "../../lib/bookingApi";
import { formatDate, formatDateTime, formatMoney, formatTime, formatTimeRange } from "../../lib/format";
import { messages } from "../../lib/messages";
import { describeWriteError } from "../../lib/outcomes";
import { historyLabel, paymentLabels, statusLabel, statusTone } from "../booking/bookingText";
import { providerKeys } from "./business";
import { DayActions } from "./DayActions";
import { ClaimCodeModal } from "./ClaimCodeModal";
import { LateOutcomeModal } from "./LateOutcomeModal";
import { MissedModal } from "./MissedModal";
import { ReasonModal } from "./ReasonModal";
import { RescheduleDrawer } from "./RescheduleDrawer";
import { approvedText, useApprove } from "./useApprove";

type Dialog = "decline" | "cancel" | "claim" | "move" | "late" | "missed" | null;

function Facts({ data }: { data: ProviderBooking }) {
  const b = data.booking;
  const phone = data.attendee.phone_e164;
  return (
    <dl className="facts">
      <dt>For</dt>
      <dd>{data.attendee.display_name}</dd>
      {phone ? (
        <>
          <dt>Phone</dt>
          <dd>
            {phone}
            {data.attendee.phone_verified ? <span className="small muted"> {messages.verifiedNumber}</span> : null}
          </dd>
        </>
      ) : null}
      <dt>Date</dt>
      <dd>{formatDate(b.appointment.start, b.time_zone)}</dd>
      <dt>Time</dt>
      <dd>{formatTimeRange(b.appointment.start, b.appointment.end, b.time_zone)}</dd>
      {b.arrived_at ? (
        <>
          <dt>{messages.arrived}</dt>
          <dd>{formatTime(b.arrived_at, b.time_zone)}</dd>
        </>
      ) : null}
      <dt>Staff</dt>
      <dd>{b.staff.display_name}</dd>
      {b.snapshot.options.length > 0 ? (
        <>
          <dt>Options</dt>
          <dd>{b.snapshot.options.map((o) => o.name).join(", ")}</dd>
        </>
      ) : null}
      <dt>Price</dt>
      <dd>{formatMoney(b.snapshot.total.amount_minor, b.snapshot.total.currency)}</dd>
      <dt>Deposit</dt>
      <dd>{paymentLabels[b.payment_status]}</dd>
      <dt>Booked by</dt>
      <dd>{data.created_by_role === "customer" ? messages.bookedByCustomer : messages.bookedByDesk}</dd>
      {data.override_reason ? (
        <>
          <dt>{messages.flagAfterHours}</dt>
          <dd className="prewrap">{data.override_reason}</dd>
        </>
      ) : null}
    </dl>
  );
}

/** The actions a role has on a booking in its state (UFS PRV-05); later stages add theirs here. */
function DeskActions({ data, open, reload }: { data: ProviderBooking; open: (d: Dialog) => void; reload: () => void }) {
  const { showMessage } = useTopMessage();
  const { writesDisabled } = useConnectivity();
  const b = data.booking;
  const approve = useApprove(b);
  const waiting = b.status === "pending" && b.awaiting_approval;
  const changeable = b.status === "confirmed" && Date.parse(b.appointment.start) > Date.now();
  if (writesDisabled) {
    return null;
  }
  return (
    <>
      <ActionError failure={approve.failure} retryIn={approve.retryIn} onRefresh={reload} />
      <div className="cluster">
        {waiting ? (
          <>
            <Button
              loading={approve.pending}
              disabled={!approve.canRun}
              onClick={async () => {
                const done = await approve.run();
                if (done) {
                  showMessage(approvedText(done));
                  reload();
                }
              }}
            >
              {messages.approve}
            </Button>
            <Button variant="secondary" disabled={approve.pending} onClick={() => open("decline")}>
              {messages.decline}
            </Button>
          </>
        ) : null}
        {changeable ? (
          <Button variant="secondary" onClick={() => open("move")}>
            {messages.reschedule}
          </Button>
        ) : null}
        {data.claimable ? (
          <Button variant="secondary" onClick={() => open("claim")}>
            {messages.generateClaimCode}
          </Button>
        ) : null}
        {changeable ? (
          <Button variant="danger" onClick={() => open("cancel")}>
            {messages.cancelBooking}
          </Button>
        ) : null}
      </div>
    </>
  );
}

function History({ data }: { data: ProviderBooking }) {
  return (
    <section aria-labelledby="panel-history">
      <h3 id="panel-history">History</h3>
      <ol className="list">
        {data.history.map((h) => (
          <li key={h.id}>
            <span className="list__main">
              <strong>{historyLabel(h)}</strong>
              <span className="small muted">
                {h.actor_display_name}, {formatDateTime(h.created_at, data.booking.time_zone)}
              </span>
              {h.reason ? <span className="small prewrap">{h.reason}</span> : null}
            </span>
          </li>
        ))}
      </ol>
    </section>
  );
}

const endings = {
  decline: { title: messages.declineTitle, note: messages.declineDeposit, submit: messages.decline, done: messages.declined },
  cancel: {
    title: messages.cancelBooking,
    note: messages.providerCancelNote,
    submit: messages.cancelBooking,
    done: messages.bookingCancelled,
  },
};

/** PRV-12 Decline request and PRV-13 Cancel booking. */
function EndDialog({
  booking,
  action,
  onDone,
  onStale,
  onClose,
}: {
  booking: Booking;
  action: "decline" | "cancel";
  onDone: (message: string) => void;
  onStale: () => void;
  onClose: () => void;
}) {
  const send = useCallback((reason: string, key: string) => deskApi[action](booking, reason, key), [action, booking]);
  const text = endings[action];
  return (
    <ReasonModal
      title={text.title}
      note={text.note}
      submitLabel={text.submit}
      send={send}
      onDone={() => onDone(text.done)}
      onStale={onStale}
      onClose={onClose}
    />
  );
}

/** PRV-05 Booking panel. It reads the booking afresh each time it opens. */
export function BookingPanel({
  providerId,
  bookingId,
  desk,
  onClose,
}: {
  providerId: string;
  bookingId: string;
  /** Owners and receptionists; the staff role records the day of its own bookings. */
  desk: boolean;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const [dialog, setDialog] = useState<Dialog>(null);
  const query = useQuery({
    queryKey: ["provider", providerId, "booking", bookingId],
    queryFn: () => deskApi.booking(providerId, bookingId),
    staleTime: 0,
  });
  const reload = useCallback(
    () => void queryClient.invalidateQueries({ queryKey: providerKeys.all(providerId) }),
    [queryClient, providerId],
  );
  const data = query.data;
  const b = data?.booking;
  const finish = (message: string) => {
    setDialog(null);
    showMessage(message);
    reload();
  };
  const stale = () => {
    setDialog(null);
    reload();
  };

  return (
    <>
      <Modal title={b?.service.name ?? "Booking"} variant="drawer" onClose={onClose}>
        {query.isPending ? <Skeleton rows={3} /> : null}
        <ActionError
          failure={query.isError ? { ...describeWriteError(query.error), refresh: true } : null}
          onRefresh={() => void query.refetch()}
        />
        {data && b ? (
          <>
            <div>
              <Badge variant={statusTone(b)}>{statusLabel(b)}</Badge>
            </div>
            {b.status_reason ? (
              <Notice tone="info">
                <strong>Reason</strong>
                <p className="prewrap">{b.status_reason}</p>
              </Notice>
            ) : null}
            <Facts data={data} />
            {data.attendee.phone_e164 ? (
              <div>
                <ButtonAnchor href={`tel:${data.attendee.phone_e164}`}>
                  {messages.call}
                </ButtonAnchor>
              </div>
            ) : null}
            {b.open_report ? <Notice tone="warning">{messages.reportOpenDesk}</Notice> : null}
            {b.open_dispute ? <Notice tone="warning">{messages.disputeOpenDesk}</Notice> : null}
            <DayActions data={data} open={setDialog} reload={reload} />
            {desk ? <DeskActions data={data} open={setDialog} reload={reload} /> : null}
            <History data={data} />
          </>
        ) : null}
        <div>
          <Button variant="secondary" onClick={onClose}>
            {messages.close}
          </Button>
        </div>
      </Modal>
      {b && (dialog === "decline" || dialog === "cancel") ? (
        <EndDialog booking={b} action={dialog} onDone={finish} onStale={stale} onClose={() => setDialog(null)} />
      ) : null}
      {b && dialog === "move" ? (
        <RescheduleDrawer booking={b} onDone={() => finish(messages.bookingMoved)} onStale={stale} onClose={() => setDialog(null)} />
      ) : null}
      {b && data && dialog === "missed" ? (
        <MissedModal data={data} onDone={() => finish(messages.markedMissed)} onStale={stale} onClose={() => setDialog(null)} />
      ) : null}
      {b && data && dialog === "late" ? (
        <LateOutcomeModal
          data={data}
          onDone={(done) => finish(done.status === "no_show" ? messages.markedMissed : messages.shortened)}
          onStale={stale}
          onClose={() => setDialog(null)}
        />
      ) : null}
      {b && dialog === "claim" ? (
        <ClaimCodeModal providerId={providerId} attendeeId={b.attendee.id} onClose={() => setDialog(null)} />
      ) : null}
    </>
  );
}
