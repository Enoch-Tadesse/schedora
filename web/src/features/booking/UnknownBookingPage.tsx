import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Navigate, useNavigate } from "react-router-dom";

import { useConnectivity } from "../../app/contexts";
import { Button, ButtonLink } from "../../components/Button";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import { formatDateTime } from "../../lib/format";
import { messages } from "../../lib/messages";
import { useMe } from "../auth/useAuth";
import { pendingAttempt, sendBooking } from "./attempt";
import { bookingFailure } from "./outcome";
import { useFinishFlow, useFlowState, type FlowState } from "./useFinishFlow";

/** BKG-05 Could not confirm: the booking may or may not exist. */
export default function UnknownBookingPage() {
  const me = useMe();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { writesDisabled } = useConnectivity();
  const { depth = 0, restart } = useFlowState();
  const finish = useFinishFlow();
  const [sending, setSending] = useState(false);
  const [again, setAgain] = useState(false);
  // Read once: a final answer clears the attempt while this page is still open.
  const [attempt, setAttempt] = useState(() => pendingAttempt(me.data?.id));
  if (!attempt && me.data) {
    const found = pendingAttempt(me.data.id);
    if (found) {
      setAttempt(found);
    }
  }

  // A dropped answer also turned writes off (GLB-03). Ask the server now, so a
  // short interruption does not keep Try again waiting for the next probe.
  const { refetch } = me;
  useEffect(() => {
    void refetch();
  }, [refetch]);

  const retry = async () => {
    if (!attempt) {
      return;
    }
    setSending(true);
    setAgain(false);
    try {
      const booking = await sendBooking(attempt);
      queryClient.setQueryData(["booking", booking.id], booking);
      void queryClient.invalidateQueries({ queryKey: ["bookings"] });
      finish(booking.id);
    } catch (error) {
      const outcome = bookingFailure(error, { slug: attempt.slug, attendeeName: attempt.summary.attendeeName });
      if (outcome.go === "unknown" || (outcome.go === "stay" && outcome.retryAfterSeconds !== undefined)) {
        setAgain(true);
        setSending(false);
        return;
      }
      // A clear answer: nothing was booked. The review step checks the request
      // again and explains what is in the way.
      navigate(attempt.reviewPath, { replace: true, state: { depth } satisfies FlowState });
    }
  };

  if (me.data === null) {
    return <Navigate to="/sign-in?return_to=%2Fbookings" replace />;
  }
  return (
    <QueryView query={me}>
      {() => (
        <section className="page page--narrow">
          <header className="page__header">
            <h1>Could not confirm</h1>
          </header>
          <Notice tone="warning" role="alert">
            {messages.unknownOutcome}
          </Notice>
          {attempt ? (
            <dl className="facts card">
              <dt>Business</dt>
              <dd>{attempt.summary.providerName}</dd>
              <dt>Service</dt>
              <dd>{attempt.summary.serviceName}</dd>
              <dt>Staff</dt>
              <dd>{attempt.summary.staffName}</dd>
              <dt>For</dt>
              <dd>{attempt.summary.attendeeName}</dd>
              <dt>Time</dt>
              <dd>{formatDateTime(attempt.request.start, attempt.summary.timeZone)}</dd>
            </dl>
          ) : null}
          {again ? (
            <Notice tone="danger" role="alert">
              {messages.stillUnknown}
            </Notice>
          ) : null}
          <div className="cluster">
            <ButtonLink to="/bookings">{messages.checkMyBookings}</ButtonLink>
            {attempt ? (
              <Button variant="secondary" loading={sending} disabled={writesDisabled} onClick={() => void retry()}>
                {messages.tryAgain}
              </Button>
            ) : restart ? (
              <ButtonLink variant="secondary" to={restart} replace state={{ depth } satisfies FlowState}>
                {messages.startAgain}
              </ButtonLink>
            ) : null}
          </div>
        </section>
      )}
    </QueryView>
  );
}
