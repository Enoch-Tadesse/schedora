import { useRef, useState, type FormEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router-dom";

import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button, ButtonLink } from "../../components/Button";
import { Field, TextAreaField } from "../../components/Field";
import { Icon } from "../../components/Icon";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import { useFocusFirstError } from "../../hooks/useFocusFirstError";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { adminApi, type ApplicationDetail } from "../../lib/adminApi";
import { categoryLabels } from "../../lib/categories";
import { formatDateTime } from "../../lib/format";
import { messages } from "../../lib/messages";
import { rewordError } from "../../lib/outcomes";
import { areaText, directionsHref } from "../booking/bookingText";
import { applicationChip, applicationStatus } from "../provider/applicationText";
import { setupSteps } from "../provider/setupSteps";
import { useWrite } from "../provider/useWrite";
import { QUEUE_KEY, queuePath } from "./adminText";
import { Files } from "./Files";

const missingChoices = [messages.missingLicence, messages.missingOwnerId, messages.missingReadable, messages.missingAddress];

function Decide({ detail: d, reload }: { detail: ApplicationDetail; reload: () => void }) {
  const [reason, setReason] = useState("");
  const [missing, setMissing] = useState<string[]>([]);
  const [other, setOther] = useState("");
  const [sending, setSending] = useState<"approved" | "rejected" | null>(null);
  const write = useWrite();
  const form = useRef<HTMLFormElement>(null);
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  useFocusFirstError(form, write.attempt);
  useLeaveConfirmation(!write.pending && (reason.trim() !== "" || missing.length > 0 || other.trim() !== ""));

  const decide = async (status: "approved" | "rejected") => {
    if (reason.trim() === "") {
      write.setFieldErrors({ reason: messages.decisionReasonNeeded });
      return;
    }
    setSending(status);
    const items = other.trim() === "" ? missing : [...missing, other.trim()];
    const done = await write.run(async () => {
      try {
        return await adminApi.decide(d.application.id, {
          status,
          reason: reason.trim(),
          ...(status === "rejected" ? { missing_items: items } : {}),
        });
      } catch (error) {
        throw rewordError(error, { SETUP_INCOMPLETE: messages.noDefaultPolicy, INVALID_TRANSITION: messages.alreadyDecided });
      }
    });
    if (done) {
      void queryClient.invalidateQueries({ queryKey: QUEUE_KEY });
      void queryClient.removeQueries({ queryKey: ["admin", "application", d.application.id] });
      showMessage(status === "approved" ? messages.businessApproved : messages.applicationTurnedDown);
      navigate(queuePath("applications"), { replace: true });
    }
  };

  return (
    <form ref={form} className="card stack" noValidate aria-labelledby="decision-heading" onSubmit={(e: FormEvent) => e.preventDefault()}>
      <h2 id="decision-heading">{messages.decision}</h2>
      <TextAreaField
        label={messages.decisionReason}
        maxLength={500}
        value={reason}
        error={write.fieldError("reason")}
        onChange={(e) => setReason(e.target.value)}
      />
      <fieldset className="choices">
        <legend>{messages.missingQuestion}</legend>
        {missingChoices.map((item) => (
          <label key={item} className="check-row">
            <input
              type="checkbox"
              checked={missing.includes(item)}
              onChange={(e) => setMissing((all) => (e.target.checked ? [...all, item] : all.filter((m) => m !== item)))}
            />
            <span>{item}</span>
          </label>
        ))}
      </fieldset>
      <Field label={messages.missingOther} maxLength={100} value={other} error={write.fieldError("missing_items")} onChange={(e) => setOther(e.target.value)} />
      <ActionError failure={write.failure} onRefresh={reload} />
      <div className="cluster">
        <Button loading={write.pending && sending === "approved"} disabled={!write.canRun} onClick={() => void decide("approved")}>
          {messages.approve}
        </Button>
        <Button variant="danger" loading={write.pending && sending === "rejected"} disabled={!write.canRun} onClick={() => void decide("rejected")}>
          {messages.reject}
        </Button>
      </div>
    </form>
  );
}

function Review({ detail: d, reload }: { detail: ApplicationDetail; reload: () => void }) {
  const { application: a, provider: p } = d;
  return (
    <>
      <header className="page__header">
        <h1>{p.name}</h1>
        <div className="cluster">
          <span className={applicationChip(a)}>{applicationStatus(a)}</span>
          <span className="small muted">{formatDateTime(a.submitted_at)}</span>
        </div>
      </header>
      <section className="card stack" aria-labelledby="business-heading">
        <h2 id="business-heading">{messages.businessDetails}</h2>
        <dl className="facts">
          <dt>{messages.category}</dt>
          <dd>{categoryLabels[p.category]}</dd>
          <dt>Address</dt>
          <dd>
            {areaText(p.sub_city, p.woreda)}, {p.region}
            <br />
            {p.landmark}
            <br />
            <a href={directionsHref(p.location.lat, p.location.lng)} target="_blank" rel="noreferrer">
              Open in maps
            </a>
          </dd>
          <dt>Phone</dt>
          <dd>
            <a href={`tel:${p.business_phone_e164}`}>{p.business_phone_e164}</a>
          </dd>
        </dl>
        <div>
          <Link to={`/admin/providers/${encodeURIComponent(p.id)}`}>{messages.openBusiness}</Link>
        </div>
      </section>
      <section className="card stack" aria-labelledby="documents-heading">
        <h2 id="documents-heading">{messages.documents}</h2>
        <Files files={d.documents} />
      </section>
      <section className="card stack" aria-labelledby="setup-heading">
        <h2 id="setup-heading">{messages.setupState}</h2>
        <ul className="plain-list stack stack--tight">
          {d.setup.map((item) => (
            <li key={item.key} className="cluster">
              <span className="setup-mark" data-done={item.done} aria-hidden="true">
                {item.done ? <Icon name="check" /> : null}
              </span>
              <span>{setupSteps[item.key].label}</span>
              <span className={item.done ? "visually-hidden" : "small muted"}>{item.done ? messages.stepDone : messages.stepToDo}</span>
            </li>
          ))}
        </ul>
      </section>
      {a.status === "submitted" ? (
        <Decide detail={d} reload={reload} />
      ) : (
        <Notice tone="info">
          <strong>{messages.alreadyDecided}</strong>
          {a.reason ? <p className="prewrap">{a.reason}</p> : null}
        </Notice>
      )}
    </>
  );
}

/** ADM-02 Application review. */
export default function ApplicationReviewPage() {
  const { id = "" } = useParams();
  const query = useQuery({ queryKey: ["admin", "application", id], queryFn: () => adminApi.application(id), staleTime: 0 });
  return (
    <article className="page">
      <QueryView query={query} home="/admin">
        {(detail) => <Review detail={detail} reload={() => void query.refetch()} />}
      </QueryView>
      <div>
        <ButtonLink variant="secondary" to={queuePath("applications")}>
          {messages.toQueue}
        </ButtonLink>
      </div>
    </article>
  );
}
