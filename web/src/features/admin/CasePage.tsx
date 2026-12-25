import { useCallback, useRef, useState, type FormEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router-dom";

import { Badge } from "@/components/ui/badge";
import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button, ButtonLink } from "../../components/Button";
import { TextAreaField } from "../../components/Field";
import { Icon } from "../../components/Icon";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { adminApi, type AdminCaseDetail, type CaseType } from "../../lib/adminApi";
import { formatDateTime, formatMoney } from "../../lib/format";
import { messages } from "../../lib/messages";
import { rewordTransition } from "../../lib/outcomes";
import { historyLabel, paymentLabels, statusLabel, statusTone } from "../booking/bookingText";
import { caseQueue, claimTexts, outcomeTexts, penaltyText, QUEUE_KEY, queuePath, waitingText } from "./adminText";
import { Files } from "./Files";

const NOTE_MIN = 10;
const NOTE_MAX = 2000;

function Decide({ detail: d, reload }: { detail: AdminCaseDetail; reload: () => void }) {
  const [outcome, setOutcome] = useState<string | null>(null);
  const [note, setNote] = useState("");
  const [tried, setTried] = useState(false);
  const [sent, setSent] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const { type, id } = d.case;
  useLeaveConfirmation(!sent && (outcome !== null || note.trim() !== ""));

  const send = useCallback(
    async (key: string, decision: string, text: string) => {
      try {
        return await adminApi.resolve(type, id, decision, text, key);
      } catch (error) {
        throw rewordTransition(error, messages.alreadyResolved);
      }
    },
    [type, id],
  );
  const action = useIdempotentAction(send);
  const length = [...note.trim()].length;
  const noteFits = length >= NOTE_MIN && length <= NOTE_MAX;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setTried(true);
    if (outcome === null || !noteFits) {
      form.current?.querySelector<HTMLElement>(outcome === null ? "input" : "textarea")?.focus();
      return;
    }
    if (await action.run(outcome, note.trim())) {
      setSent(true);
      void queryClient.invalidateQueries({ queryKey: QUEUE_KEY });
      void queryClient.removeQueries({ queryKey: ["admin", "case", id] });
      showMessage(messages.caseDecided);
      navigate(queuePath(caseQueue[type]), { replace: true });
    }
  };

  return (
    <form ref={form} className="card stack" noValidate aria-labelledby="decision-heading" onSubmit={(e) => void submit(e)}>
      <h2 id="decision-heading">{messages.yourDecision}</h2>
      <fieldset className="choices" aria-labelledby="decision-heading" aria-invalid={tried && outcome === null ? true : undefined}>
        {d.outcomes.map((value) => (
          <label key={value} className="choice">
            <input type="radio" name="outcome" checked={outcome === value} onChange={() => setOutcome(value)} />
            <span className="choice__text">
              <strong>{outcomeTexts[value]?.label ?? value}</strong>
              <span className="small muted">{outcomeTexts[value]?.effect}</span>
            </span>
          </label>
        ))}
        {tried && outcome === null ? (
          <p className="field__error" role="alert">
            <Icon name="error" />
            <span>{messages.outcomeNeeded}</span>
          </p>
        ) : null}
      </fieldset>
      <TextAreaField
        label={messages.decisionNote}
        hint={messages.explanationHint}
        rows={4}
        maxLength={NOTE_MAX}
        value={note}
        error={(tried && !noteFits) || action.failure?.fields?.["note"] ? messages.explanationLength : null}
        onChange={(e) => setNote(e.target.value)}
      />
      <ActionError failure={action.failure} retryIn={action.retryIn} onRefresh={reload} />
      <div>
        <Button type="submit" loading={action.pending} disabled={!action.canRun}>
          {messages.resolve}
        </Button>
      </div>
    </form>
  );
}

function Case({ detail: d, reload }: { detail: AdminCaseDetail; reload: () => void }) {
  const { booking: b, dispute, report } = d;
  const zone = b.time_zone;
  const outcome = dispute?.outcome ?? (report && report.status !== "open" ? report.status : null);
  const note = dispute?.resolution_note ?? report?.resolution_note;
  return (
    <>
      <header className="page__header">
        <h1>{dispute ? messages.disputeCase : messages.reportCase}</h1>
        <p>
          {d.case.customer.display_name},{" "}
          <Link to={`/admin/providers/${encodeURIComponent(d.case.provider.id)}`}>{d.case.provider.name}</Link>
        </p>
        {outcome ? null : <p className="small muted">{waitingText(d.case.age_hours)}</p>}
      </header>
      <div className="split split--even">
        <div className="page">
          <section className="card stack" aria-labelledby="claim-heading">
            <h2 id="claim-heading">{messages.customerSays}</h2>
            {dispute ? <strong>{claimTexts[dispute.claim_type]}</strong> : null}
            <p className="prewrap">{dispute?.reason ?? report?.description}</p>
            <h3>{messages.evidence}</h3>
            <Files files={d.evidence} />
          </section>
          <section className="card stack" aria-labelledby="booking-heading">
            <h2 id="booking-heading">{messages.theBooking}</h2>
            <dl className="facts">
              <dt>Status</dt>
              <dd>
                <Badge variant={statusTone(b)}>{statusLabel(b)}</Badge>
              </dd>
              {dispute ? (
                <>
                  <dt>Penalty</dt>
                  <dd>{penaltyText(b)}</dd>
                </>
              ) : null}
              <dt>Service</dt>
              <dd>
                {b.service.name}, {b.staff.display_name}
              </dd>
              <dt>Time</dt>
              <dd className="tabular">{formatDateTime(b.appointment.start, zone)}</dd>
              <dt>Price</dt>
              <dd>{formatMoney(b.snapshot.total.amount_minor, b.snapshot.total.currency)}</dd>
              {b.payment_status === "not_required" ? null : (
                <>
                  <dt>Deposit</dt>
                  <dd>{paymentLabels[b.payment_status]}</dd>
                </>
              )}
            </dl>
          </section>
          <section className="card stack" aria-labelledby="history-heading">
            <h2 id="history-heading">{messages.whatHappened}</h2>
            <ol className="list">
              {d.history.map((h) => (
                <li key={h.id}>
                  <span className="list__main">
                    <strong>{historyLabel(h)}</strong>
                    <span className="small muted">
                      {h.actor_display_name}, {formatDateTime(h.created_at, zone)}
                    </span>
                    {h.reason ? <span className="small">{h.reason}</span> : null}
                  </span>
                </li>
              ))}
            </ol>
          </section>
        </div>
        <div className="split__side">
          {outcome ? (
            <Notice tone="info">
              <strong>{outcomeTexts[outcome]?.label ?? outcome}</strong>
              {note ? <p className="prewrap">{note}</p> : null}
            </Notice>
          ) : (
            <Decide detail={d} reload={reload} />
          )}
        </div>
      </div>
    </>
  );
}

function CasePage({ type }: { type: CaseType }) {
  const { id = "" } = useParams();
  const query = useQuery({ queryKey: ["admin", "case", id], queryFn: () => adminApi.case(type, id), staleTime: 0 });
  return (
    <article className="page">
      <QueryView query={query} home="/admin">
        {(detail) => <Case detail={detail} reload={() => void query.refetch()} />}
      </QueryView>
      <div>
        <ButtonLink variant="secondary" to={queuePath(caseQueue[type])}>
          {messages.toQueue}
        </ButtonLink>
      </div>
    </article>
  );
}

/** ADM-03 Dispute case. */
export function DisputeCasePage() {
  return <CasePage type="dispute" />;
}

/** ADM-04 Provider-failure report case. */
export function ReportCasePage() {
  return <CasePage type="provider_failure_report" />;
}
