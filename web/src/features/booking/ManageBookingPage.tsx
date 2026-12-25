import { useState } from "react";
import { useLocation, useParams } from "react-router-dom";

import { Badge } from "@/components/ui/badge";
import { useTopMessage } from "../../app/contexts";
import { Button, ButtonAnchor, ButtonLink } from "../../components/Button";
import { Field } from "../../components/Field";
import { Notice } from "../../components/Notice";
import type { ManagedBooking } from "../../lib/bookingApi";
import { formatDate, formatDateTime, formatTimeRange } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { useMe } from "../auth/useAuth";
import { blockTexts, directionsHref, reschedulesText, statusLabels, statusTone } from "./bookingText";
import { isActive, managedBlock, managePath, type ManageState } from "./manage";
import { ManageCancel, ManageGate } from "./ManageGate";

function NewLink({ url }: { url: string }) {
  const { showMessage } = useTopMessage();
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(url);
      showMessage(messages.copied);
    } catch {
      showMessage(messages.copyFailed);
    }
  };
  return (
    <Notice tone="success" role="status">
      <div className="stack stack--tight">
        <p>{messages.useNewLink}</p>
        <Field label={messages.newLink} readOnly value={url} onFocus={(e) => e.currentTarget.select()} />
        <div>
          <Button variant="secondary" onClick={() => void copy()}>
            {messages.copy}
          </Button>
        </div>
      </div>
    </Notice>
  );
}

function Manage({ token, booking: b }: { token: string; booking: ManagedBooking }) {
  const me = useMe();
  const { newLink } = (useLocation().state as ManageState | null) ?? {};
  const [cancelling, setCancelling] = useState(false);
  const block = managedBlock(b);
  const active = isActive(b);
  const freeUntil = b.free_cancel_until ?? b.cancellation_cutoff_at;
  return (
    <article className="page">
      <header className="page__header">
        <h1>{b.service_name}</h1>
        <p>{b.provider_name}</p>
        <div>
          <Badge variant={statusTone(b)}>{statusLabels[b.status]}</Badge>
        </div>
      </header>
      {newLink && active ? <NewLink url={newLink} /> : null}
      <dl className="facts card">
        <dt>For</dt>
        <dd>{b.attendee_first_name}</dd>
        <dt>Date</dt>
        <dd>{formatDate(b.appointment.start, b.time_zone)}</dd>
        <dt>Time</dt>
        <dd>{formatTimeRange(b.appointment.start, b.appointment.end, b.time_zone)}</dd>
        <dt>Place</dt>
        <dd>{b.landmark}</dd>
      </dl>
      <div className="cluster">
        <ButtonAnchor
          rel="noreferrer"
          href={directionsHref(b.location.lat, b.location.lng)}
        >
          Directions
        </ButtonAnchor>
        {me.data ? (
          <ButtonLink variant="secondary" to="/bookings">
            {messages.myBookings}
          </ButtonLink>
        ) : null}
      </div>
      {active ? (
        <section className="stack stack--tight" aria-labelledby="changes-title">
          <h2 id="changes-title">Changing your mind</h2>
          {b.status === "pending" ? (
            <>
              <p>{messages.cancelRequestFree}</p>
              <p className="small muted">{messages.requestsFixed}</p>
            </>
          ) : (
            <>
              <p>
                {new Date(freeUntil) < new Date()
                  ? messages.cutoffPassed
                  : fillMessage(b.free_cancel_until ? messages.cancelFreeMoved : messages.cancelFreeUntil, { time: formatDateTime(freeUntil, b.time_zone) })}
              </p>
              <p>{block === "cutoff" ? blockTexts.cutoff : reschedulesText(b.reschedules_left)}</p>
            </>
          )}
          <div className="cluster">
            {block === null ? (
              <ButtonLink to={`${managePath(token)}/reschedule`}>{messages.reschedule}</ButtonLink>
            ) : null}
            <Button variant="danger" onClick={() => setCancelling(true)}>
              {messages.cancelBooking}
            </Button>
          </div>
        </section>
      ) : null}
      {cancelling ? <ManageCancel token={token} booking={b} onClose={() => setCancelling(false)} /> : null}
    </article>
  );
}

/** MNG-01 Manage booking, and MNG-04 once the link no longer works. */
export default function ManageBookingPage() {
  const { token = "" } = useParams();
  return (
    <ManageGate key={token} token={token}>
      {(b) => <Manage token={token} booking={b} />}
    </ManageGate>
  );
}
