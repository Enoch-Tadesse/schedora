import { useCallback, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";

import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { TextAreaField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { Notice } from "../../components/Notice";
import { Skeleton } from "../../components/Skeleton";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { ApiError } from "../../lib/api";
import { bookingApi, type Booking, type CancellationPreview } from "../../lib/bookingApi";
import { formatDateTime, formatMoney } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { describeWriteError, rewordTransition } from "../../lib/outcomes";

type Cancellable = Pick<Booking, "status" | "time_zone" | "version">;

/** What cancelling costs, in short sentences. */
function consequences(b: Cancellable, p: CancellationPreview): string[] {
  const amount = formatMoney(p.deposit_effect.amount_minor, p.deposit_effect.currency);
  const kept = p.consequence === "deposit_forfeited";
  const back = !kept && p.deposit_effect.amount_minor > 0 ? [fillMessage(messages.cancelDepositBack, { amount })] : [];
  if (b.status === "pending") {
    return [messages.cancelRequestFree, ...back];
  }
  if (!p.late) {
    const until = fillMessage(messages.cancelFreeUntil, { time: formatDateTime(p.cutoff_at, b.time_zone) });
    return [messages.cancelOnTime, until, ...back];
  }
  if (p.consequence === "none") {
    return [messages.cancelLate, messages.cancelLateNothing, ...back];
  }
  const penalty = kept ? fillMessage(messages.cancelDepositKept, { amount }) : messages.cancelStrike;
  return [messages.cancelLate, penalty, messages.penaltyDelay, ...back];
}

/** The server says what cancelling costs before anything is sent. */
export function CancelDialog<T>({
  booking: b,
  previewKey,
  preview: loadPreview,
  cancel,
  takesReason = false,
  onDone,
  onRefresh,
  onClose,
}: {
  booking: Cancellable;
  previewKey: readonly unknown[];
  preview: () => Promise<CancellationPreview>;
  cancel: (acknowledged: boolean, reason: string, idempotencyKey: string) => Promise<T>;
  takesReason?: boolean;
  onDone: (result: T) => void;
  /** Reloads the booking after it changed or ended elsewhere. */
  onRefresh: () => void;
  onClose: () => void;
}) {
  const { showMessage } = useTopMessage();
  const [reason, setReason] = useState("");
  const [understood, setUnderstood] = useState(false);
  const [asked, setAsked] = useState(false);
  const preview = useQuery({
    queryKey: [...previewKey, "cancellation-preview", b.version],
    queryFn: loadPreview,
    staleTime: 0,
    gcTime: 0,
  });
  const { refetch } = preview;
  const send = useCallback(
    async (key: string, acknowledged: boolean, why: string) => {
      try {
        return await cancel(acknowledged, why, key);
      } catch (error) {
        // The cutoff passed while this was open: show the new consequence.
        if (error instanceof ApiError && error.code === "CONSEQUENCE_NOT_ACKNOWLEDGED") {
          setUnderstood(false);
          await refetch();
        }
        throw rewordTransition(error, messages.alreadyEnded);
      }
    },
    [cancel, refetch],
  );
  const action = useIdempotentAction(send);

  const refresh = () => {
    onRefresh();
    onClose();
  };
  const submit = async () => {
    if (preview.data?.late && !understood) {
      setAsked(true);
      return;
    }
    const done = await action.run(understood, reason.trim());
    if (done) {
      showMessage(messages.bookingCancelled);
      onClose();
      onDone(done);
    }
  };

  const readFailure = preview.isError
    ? describeWriteError(rewordTransition(preview.error, messages.alreadyEnded))
    : null;
  return (
    <Modal title={messages.cancelBooking} onClose={onClose}>
      {preview.isPending ? <Skeleton rows={2} /> : null}
      <ActionError failure={readFailure ? { ...readFailure, refresh: true } : null} onRefresh={refresh} />
      {preview.data ? (
        <>
          <Notice tone={preview.data.late ? "warning" : "info"}>
            {consequences(b, preview.data).map((line) => (
              <p key={line}>{line}</p>
            ))}
          </Notice>
          {takesReason ? (
            <TextAreaField
              label={messages.reasonOptional}
              maxLength={500}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
          ) : null}
          {preview.data.late ? (
            <label className="check-row">
              <input type="checkbox" checked={understood} onChange={(e) => setUnderstood(e.target.checked)} />
              <span>{messages.acknowledge}</span>
            </label>
          ) : null}
          {asked && !understood && preview.data.late ? (
            <Notice tone="danger" role="alert">
              {messages.acknowledgeRequired}
            </Notice>
          ) : null}
        </>
      ) : null}
      <ActionError failure={action.failure} retryIn={action.retryIn} onRefresh={refresh} />
      <div className="cluster">
        <Button
          variant="danger"
          loading={action.pending}
          disabled={!action.canRun || !preview.data}
          onClick={() => void submit()}
        >
          {messages.cancelBooking}
        </Button>
        <Button variant="secondary" onClick={onClose}>
          {messages.keepBooking}
        </Button>
      </div>
    </Modal>
  );
}

/** CUS-04 Cancel booking. */
export function CancelModal({ booking: b, onClose }: { booking: Booking; onClose: () => void }) {
  const queryClient = useQueryClient();
  const reload = () => {
    void queryClient.invalidateQueries({ queryKey: ["booking", b.id] });
    void queryClient.invalidateQueries({ queryKey: ["bookings"] });
  };
  const cancel = useCallback(
    (acknowledged: boolean, reason: string, key: string) =>
      bookingApi.cancel(
        b.id,
        { expected_version: b.version, acknowledge_consequence: acknowledged, ...(reason ? { reason } : {}) },
        key,
      ),
    [b.id, b.version],
  );
  return (
    <CancelDialog
      booking={b}
      previewKey={["booking", b.id]}
      preview={() => bookingApi.cancellationPreview(b.id)}
      cancel={cancel}
      takesReason
      onDone={(done) => {
        queryClient.setQueryData(["booking", b.id], done);
        void queryClient.invalidateQueries({ queryKey: ["bookings"] });
      }}
      onRefresh={reload}
      onClose={onClose}
    />
  );
}
