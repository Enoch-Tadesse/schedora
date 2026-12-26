import { useRef, useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";

import { Badge } from "@/components/ui/badge";
import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { Field, SelectField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { QueryView } from "../../components/QueryView";
import { useFocusFirstError } from "../../hooks/useFocusFirstError";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { formatDate } from "../../lib/format";
import { messages } from "../../lib/messages";
import { providerApi, type CreatePolicyRequest, type PolicyVersion, type Service } from "../../lib/providerApi";
import { BusinessGate } from "./BusinessGate";
import { dollarsToMinor, providerKeys, toInt, usePolicies, useServices } from "./business";
import { consequenceLabels, depositLabel } from "./policyText";
import { useWrite } from "./useWrite";

/** Platform maximums shown on PRV-25; the server enforces the live values. */
const LIMITS = { cutoffHours: 72, depositPercent: 50, reschedules: 5 };

interface PolicyDraft {
  cutoff: string;
  consequence: CreatePolicyRequest["late_cancel_consequence"];
  reschedules: string;
  depositType: CreatePolicyRequest["deposit_type"];
  depositValue: string;
  makeDefault: boolean;
}

const emptyDraft: PolicyDraft = {
  cutoff: "24",
  consequence: "none",
  reschedules: "2",
  depositType: "none",
  depositValue: "",
  makeDefault: true,
};

function policyRequest(d: PolicyDraft): { body?: CreatePolicyRequest; problems: Record<string, string> } {
  const problems: Record<string, string> = {};
  const cutoff = toInt(d.cutoff);
  if (cutoff === null || cutoff < 0 || cutoff > LIMITS.cutoffHours) {
    problems.cancellation_cutoff_hours = `Use 0 to ${LIMITS.cutoffHours} hours`;
  }
  const reschedules = toInt(d.reschedules);
  if (reschedules === null || reschedules < 0 || reschedules > LIMITS.reschedules) {
    problems.reschedule_limit = `Use 0 to ${LIMITS.reschedules}`;
  }
  let depositValue = 0;
  if (d.depositType === "fixed") {
    const minor = dollarsToMinor(d.depositValue);
    if (minor === null || minor <= 0) problems.deposit_value = "Enter an amount in dollars";
    else depositValue = minor;
  } else if (d.depositType === "percent") {
    const pct = Number(d.depositValue);
    if (!/^\d+(\.\d{1,2})?$/.test(d.depositValue.trim()) || pct <= 0 || pct > LIMITS.depositPercent) {
      problems.deposit_value = `Use more than 0 and up to ${LIMITS.depositPercent}%`;
    } else {
      depositValue = Math.round(pct * 100);
    }
  }
  if (d.consequence === "deposit_forfeited" && d.depositType === "none") {
    problems.late_cancel_consequence = "Keeping the deposit needs a deposit";
  }
  if (Object.keys(problems).length > 0 || cutoff === null || reschedules === null) {
    return { problems };
  }
  return {
    problems,
    body: {
      cancellation_cutoff_hours: cutoff,
      late_cancel_consequence: d.consequence,
      reschedule_limit: reschedules,
      deposit_type: d.depositType,
      deposit_value: depositValue,
    },
  };
}

/** PRV-25 New policy version. */
function NewPolicyDrawer({ providerId, onClose }: { providerId: string; onClose: () => void }) {
  const [draft, setDraft] = useState<PolicyDraft>(emptyDraft);
  const write = useWrite();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const form = useRef<HTMLFormElement>(null);
  useFocusFirstError(form, write.attempt);
  useLeaveConfirmation(JSON.stringify(draft) !== JSON.stringify(emptyDraft) && !write.pending);
  const set = (patch: Partial<PolicyDraft>) => setDraft((d) => ({ ...d, ...patch }));

  const onSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const { body, problems } = policyRequest(draft);
    if (!body) {
      write.setFieldErrors(problems);
      return;
    }
    const done = await write.run(async () => {
      const created = await providerApi.createPolicy(providerId, body);
      if (draft.makeDefault) {
        await providerApi.setDefaultPolicy(providerId, created.id);
      }
      return created;
    });
    if (done) {
      await queryClient.invalidateQueries({ queryKey: providerKeys.all(providerId) });
      showMessage(messages.created);
      onClose();
    }
  };

  const err = write.fieldError;
  return (
    <Modal title="New policy version" onClose={onClose}>
      <form ref={form} className="stack" noValidate onSubmit={(e) => void onSubmit(e)}>
        <Field
          label="Cancellation cutoff (hours before the start)"
          hint={`Up to ${LIMITS.cutoffHours} hours`}
          inputMode="numeric"
          className="tabular"
          value={draft.cutoff}
          error={err("cancellation_cutoff_hours")}
          onChange={(e) => set({ cutoff: e.target.value })}
        />
        <SelectField
          label="Late cancellation"
          value={draft.consequence}
          error={err("late_cancel_consequence")}
          onChange={(e) => set({ consequence: e.target.value as PolicyDraft["consequence"] })}
        >
          {Object.entries(consequenceLabels).map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </SelectField>
        <Field
          label="Reschedules per booking"
          hint={`Up to ${LIMITS.reschedules}`}
          inputMode="numeric"
          className="tabular"
          value={draft.reschedules}
          error={err("reschedule_limit")}
          onChange={(e) => set({ reschedules: e.target.value })}
        />
        <SelectField
          label="Deposit"
          value={draft.depositType}
          error={err("deposit_type")}
          onChange={(e) => set({ depositType: e.target.value as PolicyDraft["depositType"], depositValue: "" })}
        >
          <option value="none">No deposit</option>
          <option value="fixed">Fixed amount</option>
          <option value="percent">Percentage of the price</option>
        </SelectField>
        {draft.depositType !== "none" ? (
          <Field
            label={draft.depositType === "fixed" ? "Deposit ($)" : "Deposit (%)"}
            hint={draft.depositType === "percent" ? `Up to ${LIMITS.depositPercent}%` : "Not more than the service price"}
            inputMode="decimal"
            className="tabular"
            value={draft.depositValue}
            error={err("deposit_value")}
            onChange={(e) => set({ depositValue: e.target.value })}
          />
        ) : null}
        <label className="check-row">
          <input type="checkbox" checked={draft.makeDefault} onChange={(e) => set({ makeDefault: e.target.checked })} />
          <span>Make this the default</span>
        </label>
        <p className="small muted">{messages.policyNote}</p>
        <ActionError failure={write.failure} />
        <div className="cluster">
          <Button type="submit" loading={write.pending} disabled={!write.canRun}>
            Create
          </Button>
          <Button variant="quiet" onClick={onClose}>
            {messages.cancel}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function PolicyRow({
  providerId,
  policy,
  services,
}: {
  providerId: string;
  policy: PolicyVersion;
  services: Service[];
}) {
  const write = useWrite();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const overrides = services.filter((s) => policy.override_service_ids.includes(s.id));
  const makeDefault = async () => {
    const done = await write.run(() => providerApi.setDefaultPolicy(providerId, policy.id));
    if (done) {
      await queryClient.invalidateQueries({ queryKey: providerKeys.all(providerId) });
      showMessage(messages.defaultMade);
    }
  };
  return (
    <li className="list__row">
      <div className="list__main">
        <strong className="tabular">
          {policy.cancellation_cutoff_hours} hour cutoff, {consequenceLabels[policy.late_cancel_consequence]?.toLowerCase()}
        </strong>
        <span className="small muted tabular">
          {depositLabel(policy)}, {policy.reschedule_limit} {policy.reschedule_limit === 1 ? "reschedule" : "reschedules"}
          , created {formatDate(policy.created_at, undefined, "short")}
        </span>
        {overrides.length > 0 ? (
          <span className="small">
            Used by{" "}
            {overrides.map((s, i) => (
              <span key={s.id}>
                {i > 0 ? ", " : ""}
                <Link to={`/business/services/${encodeURIComponent(s.id)}`}>{s.name}</Link>
              </span>
            ))}
          </span>
        ) : null}
        <ActionError failure={write.failure} />
      </div>
      <div className="cluster">
        {policy.in_use_as_default ? (
          <Badge variant="success">Default</Badge>
        ) : (
          <Button variant="secondary" loading={write.pending} disabled={!write.canRun} onClick={() => void makeDefault()}>
            Make default
          </Button>
        )}
      </div>
    </li>
  );
}

function Policies({ providerId }: { providerId: string }) {
  const policies = usePolicies(providerId);
  const services = useServices(providerId);
  const [drawer, setDrawer] = useState(false);
  return (
    <section className="page">
      <div className="page__top">
        <header className="page__header">
          <h1>Policies</h1>
          <p className="page__lede">{messages.policyNote}</p>
        </header>
        <Button onClick={() => setDrawer(true)}>New version</Button>
      </div>
      <QueryView query={policies} home="/business/calendar">
        {(items) =>
          items.length === 0 ? (
            <EmptyState title={messages.policiesEmpty} />
          ) : (
            <ul className="list card">
              {items.map((p) => (
                <PolicyRow key={p.id} providerId={providerId} policy={p} services={services.data ?? []} />
              ))}
            </ul>
          )
        }
      </QueryView>
      {drawer ? <NewPolicyDrawer providerId={providerId} onClose={() => setDrawer(false)} /> : null}
    </section>
  );
}

/** PRV-24 Policies (owner). */
export default function PoliciesPage() {
  return <BusinessGate ownerOnly>{(b) => <Policies providerId={b.provider.id} />}</BusinessGate>;
}
