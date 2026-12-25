import { useRef, useState, type FormEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";

import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button, ButtonLink } from "../../components/Button";
import { Field, SelectField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { QueryView } from "../../components/QueryView";
import { useFocusFirstError } from "../../hooks/useFocusFirstError";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { adminApi } from "../../lib/adminApi";
import { categoryLabels } from "../../lib/categories";
import { formatDate } from "../../lib/format";
import { messages } from "../../lib/messages";
import type { Provider } from "../../lib/providerApi";
import { areaText } from "../booking/bookingText";
import { useWrite } from "../provider/useWrite";
import { providerStatusChip, providerStatusTexts } from "./adminText";

function CorrectModal({ provider: p, onSaved, onClose }: { provider: Provider; onSaved: (p: Provider) => void; onClose: () => void }) {
  const [category, setCategory] = useState<string>(p.category);
  const [region, setRegion] = useState(p.region);
  const [reason, setReason] = useState("");
  const write = useWrite();
  const form = useRef<HTMLFormElement>(null);
  useFocusFirstError(form, write.attempt);
  const changed = category !== p.category || region.trim() !== p.region;
  useLeaveConfirmation(!write.pending && (changed || reason.trim() !== ""));

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const problems: Record<string, string> = {};
    if (region.trim() === "") {
      problems.region = messages.regionNeeded;
    } else if (!changed) {
      problems.category = messages.nothingChanged;
    }
    if (reason.trim() === "") {
      problems.reason = messages.decisionReasonNeeded;
    }
    if (Object.keys(problems).length > 0) {
      write.setFieldErrors(problems);
      return;
    }
    const saved = await write.run(() =>
      adminApi.correct(p.id, {
        ...(category === p.category ? {} : { category }),
        ...(region.trim() === p.region ? {} : { region: region.trim() }),
        reason: reason.trim(),
      }),
    );
    if (saved) {
      onSaved(saved);
    }
  };
  return (
    <Modal title={messages.correctDetails} onClose={onClose}>
      <form ref={form} className="stack" noValidate onSubmit={(e) => void submit(e)}>
        <SelectField label={messages.category} value={category} error={write.fieldError("category")} onChange={(e) => setCategory(e.target.value)}>
          {Object.entries(categoryLabels).map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </SelectField>
        <Field label={messages.region} value={region} error={write.fieldError("region")} onChange={(e) => setRegion(e.target.value)} />
        <Field label={messages.correctionReason} maxLength={500} value={reason} error={write.fieldError("reason")} onChange={(e) => setReason(e.target.value)} />
        <ActionError failure={write.failure} />
        <div className="cluster">
          <Button type="submit" loading={write.pending} disabled={!write.canRun}>
            {messages.save}
          </Button>
          <Button variant="secondary" onClick={onClose}>
            {messages.cancel}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function Details({ provider: p, onSaved }: { provider: Provider; onSaved: (p: Provider) => void }) {
  const [editing, setEditing] = useState(false);
  return (
    <>
      <header className="page__header">
        <h1>{p.name}</h1>
        <div>
          <span className={providerStatusChip(p.status)}>{providerStatusTexts[p.status]}</span>
        </div>
      </header>
      <dl className="facts card">
        <dt>{messages.verifiedOn}</dt>
        <dd>{p.verified_at ? formatDate(p.verified_at) : messages.notVerified}</dd>
        <dt>{messages.reliability}</dt>
        <dd>{Math.round(p.reliability_score)}%</dd>
        <dt>{messages.category}</dt>
        <dd>{categoryLabels[p.category]}</dd>
        <dt>{messages.region}</dt>
        <dd>{p.region}</dd>
        <dt>Address</dt>
        <dd>
          {areaText(p.sub_city, p.woreda)}
          <br />
          {p.landmark}
        </dd>
        <dt>Phone</dt>
        <dd>
          <a href={`tel:${p.business_phone_e164}`}>{p.business_phone_e164}</a>
        </dd>
      </dl>
      <div className="cluster">
        <Button variant="secondary" onClick={() => setEditing(true)}>
          {messages.correctDetails}
        </Button>
        {p.status === "verified" ? <Link to={`/p/${encodeURIComponent(p.slug)}`}>{messages.seeBusinessPage}</Link> : null}
      </div>
      {editing ? (
        <CorrectModal
          provider={p}
          onClose={() => setEditing(false)}
          onSaved={(saved) => {
            setEditing(false);
            onSaved(saved);
          }}
        />
      ) : null}
    </>
  );
}

/** ADM-10 Provider: status, verification, category and region. */
export default function ProviderAdminPage() {
  const { id = "" } = useParams();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const key = ["admin", "provider", id];
  const query = useQuery({ queryKey: key, queryFn: () => adminApi.provider(id), staleTime: 0 });
  return (
    <article className="page page--narrow">
      <QueryView query={query} home="/admin">
        {(p) => (
          <Details
            provider={p}
            onSaved={(saved) => {
              queryClient.setQueryData(key, saved);
              showMessage(messages.saved);
            }}
          />
        )}
      </QueryView>
      <div>
        <ButtonLink variant="secondary" to="/admin">
          {messages.toQueue}
        </ButtonLink>
      </div>
    </article>
  );
}
