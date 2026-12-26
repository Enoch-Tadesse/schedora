import { useRef, useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router-dom";

import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button, ButtonLink } from "../../components/Button";
import { Field, SelectField, TextAreaField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { QueryView } from "../../components/QueryView";
import { NotFoundPage } from "../../components/StatusPages";
import { Skeleton } from "../../components/Skeleton";
import { useFocusFirstError } from "../../hooks/useFocusFirstError";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { formatMoney } from "../../lib/format";
import { messages } from "../../lib/messages";
import {
  providerApi,
  type PolicyVersion,
  type Provider,
  type Service,
  type ServiceOption,
  type Staff,
} from "../../lib/providerApi";
import { useEligibilityChange } from "../schedules/useEligibilityChange";
import { BusinessGate } from "./BusinessGate";
import { dollarsToMinor, minorToDollars, providerKeys, toInt, usePolicies, useProvider, useServices, useStaff } from "./business";
import { policySummary } from "./policyText";
import { useWrite } from "./useWrite";

interface Draft {
  name: string;
  description: string;
  arrivalNotes: string;
  duration: string;
  bufferBefore: string;
  bufferAfter: string;
  price: string;
  sensitive: boolean;
  policyId: string;
}

function draftOf(service: Service | undefined, provider: Provider): Draft {
  if (!service) {
    return {
      name: "",
      description: "",
      arrivalNotes: "",
      duration: "30",
      bufferBefore: "0",
      bufferAfter: "0",
      price: "",
      sensitive: provider.category === "clinic",
      policyId: "",
    };
  }
  return {
    name: service.name,
    description: service.description ?? "",
    arrivalNotes: service.arrival_notes ?? "",
    duration: String(service.duration_minutes),
    bufferBefore: String(service.buffer_before_minutes),
    bufferAfter: String(service.buffer_after_minutes),
    price: minorToDollars(service.price.amount_minor),
    sensitive: service.sensitive,
    policyId: service.policy_version_id ?? "",
  };
}

/** Client checks matching the server's (UFS PRV-23); the server stays the authority. */
function draftProblems(d: Draft): Record<string, string> {
  const p: Record<string, string> = {};
  if (!d.name.trim()) p.name = "Enter a name";
  const duration = toInt(d.duration);
  if (duration === null || duration < 1 || duration > 480) p.duration_minutes = "Use 1 to 480 minutes";
  for (const [key, raw] of [
    ["buffer_before_minutes", d.bufferBefore],
    ["buffer_after_minutes", d.bufferAfter],
  ] as const) {
    const n = toInt(raw);
    if (n === null || n < 0 || n > 120) p[key] = "Use 0 to 120 minutes";
  }
  if (dollarsToMinor(d.price) === null) p.price_minor = "Enter a price in dollars, for example 45";
  return p;
}

function ServiceForm({
  providerId,
  provider,
  service,
  policies,
}: {
  providerId: string;
  provider: Provider;
  service: Service | undefined;
  policies: PolicyVersion[];
}) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const initial = useRef(draftOf(service, provider));
  const [draft, setDraft] = useState<Draft>(initial.current);
  const write = useWrite();
  const form = useRef<HTMLFormElement>(null);
  useFocusFirstError(form, write.attempt);
  const dirty = JSON.stringify(draft) !== JSON.stringify(initial.current);
  useLeaveConfirmation(dirty && !write.pending);

  const set = (patch: Partial<Draft>) => setDraft((d) => ({ ...d, ...patch }));

  const onSave = async (e: FormEvent) => {
    e.preventDefault();
    const problems = draftProblems(draft);
    if (Object.keys(problems).length > 0) {
      write.setFieldErrors(problems);
      return;
    }
    const body = {
      name: draft.name.trim(),
      description: draft.description.trim() || null,
      arrival_notes: draft.arrivalNotes.trim() || null,
      duration_minutes: Number(draft.duration),
      buffer_before_minutes: Number(draft.bufferBefore),
      buffer_after_minutes: Number(draft.bufferAfter),
      price_minor: dollarsToMinor(draft.price) ?? 0,
      sensitive: draft.sensitive,
      policy_version_id: draft.policyId || null,
    };
    const saved = await write.run(() =>
      service ? providerApi.updateService(providerId, service.id, body) : providerApi.createService(providerId, body),
    );
    if (!saved) {
      return;
    }
    initial.current = draft;
    await queryClient.invalidateQueries({ queryKey: providerKeys.all(providerId) });
    showMessage(service ? messages.saved : messages.created);
    navigate(service ? "/business/services" : `/business/services/${encodeURIComponent(saved.id)}`, {
      replace: !service,
    });
  };

  const err = write.fieldError;
  return (
    <form ref={form} className="stack" noValidate onSubmit={(e) => void onSave(e)}>
      <Field label="Name" value={draft.name} maxLength={100} error={err("name")} onChange={(e) => set({ name: e.target.value })} />
      <TextAreaField
        label="Description (optional)"
        value={draft.description}
        maxLength={1000}
        error={err("description")}
        onChange={(e) => set({ description: e.target.value })}
      />
      <div className="cluster">
        <Field
          label="Duration (minutes)"
          inputMode="numeric"
          className="tabular"
          value={draft.duration}
          error={err("duration_minutes")}
          onChange={(e) => set({ duration: e.target.value })}
        />
        <Field
          label="Price ($)"
          inputMode="decimal"
          className="tabular"
          value={draft.price}
          error={err("price_minor")}
          onChange={(e) => set({ price: e.target.value })}
        />
      </div>
      <div className="cluster">
        <Field
          label="Buffer before (minutes)"
          inputMode="numeric"
          className="tabular"
          value={draft.bufferBefore}
          error={err("buffer_before_minutes")}
          onChange={(e) => set({ bufferBefore: e.target.value })}
        />
        <Field
          label="Buffer after (minutes)"
          inputMode="numeric"
          className="tabular"
          value={draft.bufferAfter}
          error={err("buffer_after_minutes")}
          onChange={(e) => set({ bufferAfter: e.target.value })}
        />
      </div>
      <label className="check-row">
        <input type="checkbox" checked={draft.sensitive} onChange={(e) => set({ sensitive: e.target.checked })} />
        <span className="stack stack--tight">
          <span>Discreet notifications</span>
          <span className="small muted">Reminders show "Your appointment" instead of the service name.</span>
        </span>
      </label>
      <TextAreaField
        label="Arrival notes (optional)"
        hint="Shown to customers after booking"
        value={draft.arrivalNotes}
        maxLength={500}
        error={err("arrival_notes")}
        onChange={(e) => set({ arrivalNotes: e.target.value })}
      />
      <SelectField
        label="Policy"
        value={draft.policyId}
        error={err("policy_version_id")}
        onChange={(e) => set({ policyId: e.target.value })}
      >
        <option value="">Business default</option>
        {policies.map((p) => (
          <option key={p.id} value={p.id}>
            {policySummary(p, provider.default_policy_version_id === p.id)}
          </option>
        ))}
      </SelectField>
      {service ? <p className="small muted">{messages.serviceNote}</p> : null}
      <ActionError failure={write.failure} />
      <div className="cluster">
        <Button type="submit" loading={write.pending} disabled={!write.canRun}>
          {service ? "Save" : "Create service"}
        </Button>
        <ButtonLink variant="quiet" to="/business/services">
          {messages.cancel}
        </ButtonLink>
      </div>
    </form>
  );
}

function OptionRow({
  providerId,
  serviceId,
  option,
  onChanged,
}: {
  providerId: string;
  serviceId: string;
  option: ServiceOption;
  onChanged: () => Promise<void>;
}) {
  const [editing, setEditing] = useState(false);
  const write = useWrite();
  const { showMessage } = useTopMessage();
  const remove = async () => {
    const done = await write.run(() => providerApi.deleteOption(providerId, serviceId, option.id));
    if (done) {
      showMessage(messages.deleted);
      await onChanged();
    }
  };
  if (editing) {
    return (
      <li className="list__row">
        <OptionForm
          providerId={providerId}
          serviceId={serviceId}
          option={option}
          onDone={async () => {
            setEditing(false);
            await onChanged();
          }}
          onCancel={() => setEditing(false)}
        />
      </li>
    );
  }
  return (
    <li className="list__row">
      <div className="list__main">
        <strong>{option.name}</strong>
        <span className="small muted tabular">
          +{option.extra_minutes} min, +{formatMoney(option.extra_price.amount_minor, option.extra_price.currency)}
        </span>
        <ActionError failure={write.failure} />
      </div>
      <div className="cluster">
        <Button variant="secondary" onClick={() => setEditing(true)}>
          Edit
        </Button>
        <Button variant="quiet" loading={write.pending} disabled={!write.canRun} onClick={() => void remove()}>
          Delete
        </Button>
      </div>
    </li>
  );
}

function OptionForm({
  providerId,
  serviceId,
  option,
  onDone,
  onCancel,
}: {
  providerId: string;
  serviceId: string;
  option?: ServiceOption;
  onDone: () => Promise<void>;
  onCancel?: () => void;
}) {
  const [name, setName] = useState(option?.name ?? "");
  const [minutes, setMinutes] = useState(option ? String(option.extra_minutes) : "0");
  const [price, setPrice] = useState(option ? minorToDollars(option.extra_price.amount_minor) : "0");
  const write = useWrite();
  const { showMessage } = useTopMessage();
  const form = useRef<HTMLFormElement>(null);
  useFocusFirstError(form, write.attempt);

  const onSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const p: Record<string, string> = {};
    const m = toInt(minutes);
    const priceMinor = dollarsToMinor(price);
    if (!name.trim()) p.name = "Enter a name";
    if (m === null || m < 0 || m > 240) p.extra_minutes = "Use 0 to 240 minutes";
    if (priceMinor === null) p.extra_price_minor = "Enter a price in dollars";
    if (Object.keys(p).length > 0 || m === null || priceMinor === null) {
      write.setFieldErrors(p);
      return;
    }
    const body = { name: name.trim(), extra_minutes: m, extra_price_minor: priceMinor };
    const saved = await write.run(() =>
      option
        ? providerApi.updateOption(providerId, serviceId, option.id, body)
        : providerApi.createOption(providerId, serviceId, body),
    );
    if (saved) {
      showMessage(option ? messages.saved : messages.created);
      if (!option) {
        setName("");
        setMinutes("0");
        setPrice("0");
      }
      await onDone();
    }
  };

  return (
    <form ref={form} className="stack" noValidate onSubmit={(e) => void onSubmit(e)} aria-label={option ? "Edit option" : "Add an option"}>
      <Field label="Option name" value={name} maxLength={80} error={write.fieldError("name")} onChange={(e) => setName(e.target.value)} />
      <div className="cluster">
        <Field
          label="Extra minutes"
          inputMode="numeric"
          className="tabular"
          value={minutes}
          error={write.fieldError("extra_minutes")}
          onChange={(e) => setMinutes(e.target.value)}
        />
        <Field
          label="Extra price ($)"
          inputMode="decimal"
          className="tabular"
          value={price}
          error={write.fieldError("extra_price_minor")}
          onChange={(e) => setPrice(e.target.value)}
        />
      </div>
      <ActionError failure={write.failure} />
      <div className="cluster">
        <Button type="submit" variant="secondary" loading={write.pending} disabled={!write.canRun}>
          {option ? "Save option" : "Add option"}
        </Button>
        {onCancel ? (
          <Button variant="quiet" onClick={onCancel}>
            {messages.cancel}
          </Button>
        ) : null}
      </div>
    </form>
  );
}

function EligibleStaff({
  providerId,
  service,
  staff,
}: {
  providerId: string;
  service: Service;
  staff: Staff[];
}) {
  const [chosen, setChosen] = useState<Set<string>>(() => new Set(service.eligible_staff_ids));
  const change = useEligibilityChange(providerId);
  const changed =
    chosen.size !== service.eligible_staff_ids.length || service.eligible_staff_ids.some((id) => !chosen.has(id));

  const toggle = (id: string, on: boolean) =>
    setChosen((prev) => {
      const next = new Set(prev);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });

  const save = () =>
    change.start(
      service.id,
      staff
        .filter((s) => chosen.has(s.id) !== service.eligible_staff_ids.includes(s.id))
        .map((s) => ({ staff: s, performs: chosen.has(s.id) })),
      `/business/services/${encodeURIComponent(service.id)}`,
    );

  if (staff.length === 0) {
    return (
      <p className="muted">
        No staff calendars yet. <ButtonLink variant="quiet" to="/business/team">Add staff</ButtonLink>
      </p>
    );
  }
  return (
    <div className="stack">
      {staff.map((s) => (
        <label key={s.id} className="check-row">
          <input type="checkbox" checked={chosen.has(s.id)} onChange={(e) => toggle(s.id, e.target.checked)} />
          <span>{s.display_name}</span>
        </label>
      ))}
      <ActionError failure={change.failure} retryIn={change.retryIn} />
      <div className="cluster">
        <Button variant="secondary" loading={change.pending} disabled={!changed || !change.canRun} onClick={() => void save()}>
          Save staff
        </Button>
      </div>
    </div>
  );
}

function DeleteService({ providerId, service }: { providerId: string; service: Service }) {
  const [confirming, setConfirming] = useState(false);
  const write = useWrite();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const remove = async () => {
    const done = await write.run(() => providerApi.deleteService(providerId, service.id));
    if (done) {
      await queryClient.invalidateQueries({ queryKey: providerKeys.all(providerId) });
      showMessage(messages.deleted);
      navigate("/business/services", { replace: true });
    }
  };
  return (
    <>
      <div className="cluster">
        <Button variant="danger" onClick={() => setConfirming(true)}>
          Delete service
        </Button>
      </div>
      {confirming ? (
        <Modal title={`Delete ${service.name}?`} onClose={() => setConfirming(false)}>
          <p>Customers can no longer book it. Existing bookings stay as they are.</p>
          <ActionError failure={write.failure} />
          <div className="cluster">
            <Button variant="danger" loading={write.pending} disabled={!write.canRun} onClick={() => void remove()}>
              Delete service
            </Button>
            <Button variant="quiet" onClick={() => setConfirming(false)}>
              {messages.cancel}
            </Button>
          </div>
        </Modal>
      ) : null}
    </>
  );
}

function Editor({ providerId, serviceId }: { providerId: string; serviceId: string }) {
  const isNew = serviceId === "new";
  const queryClient = useQueryClient();
  const provider = useProvider(providerId);
  const services = useServices(providerId);
  const policies = usePolicies(providerId);
  const staff = useStaff(providerId, !isNew);

  if (provider.isPending || services.isPending || policies.isPending) {
    return <Skeleton />;
  }
  if (provider.isError) {
    return <QueryView query={provider}>{() => null}</QueryView>;
  }
  if (services.isError) {
    return <QueryView query={services}>{() => null}</QueryView>;
  }
  if (policies.isError || !provider.data || !services.data || !policies.data) {
    return <QueryView query={policies}>{() => null}</QueryView>;
  }
  const service = isNew ? undefined : services.data.find((s) => s.id === serviceId);
  if (!isNew && !service) {
    return <NotFoundPage home="/business/services" />;
  }
  const refresh = () => queryClient.invalidateQueries({ queryKey: providerKeys.all(providerId) });

  return (
    <section className="page page--narrow">
      <header className="page__header">
        <h1>{service ? service.name : "New service"}</h1>
      </header>
      <ServiceForm
        key={service?.id ?? "new"}
        providerId={providerId}
        provider={provider.data}
        service={service}
        policies={policies.data}
      />
      {service ? (
        <>
          <section className="card stack" aria-labelledby="options-heading">
            <h2 id="options-heading">Options</h2>
            {service.options.length > 0 ? (
              <ul className="list">
                {service.options.map((o) => (
                  <OptionRow key={o.id} providerId={providerId} serviceId={service.id} option={o} onChanged={refresh} />
                ))}
              </ul>
            ) : (
              <p className="muted">No options. Add extras customers can choose, such as a hair wash.</p>
            )}
            <OptionForm providerId={providerId} serviceId={service.id} onDone={refresh} />
          </section>
          <section className="card stack" aria-labelledby="staff-heading">
            <h2 id="staff-heading">Who can do this service</h2>
            {staff.data ? (
              <EligibleStaff
                key={service.eligible_staff_ids.join(",")}
                providerId={providerId}
                service={service}
                staff={staff.data}
              />
            ) : (
              <Skeleton rows={2} />
            )}
          </section>
          <DeleteService providerId={providerId} service={service} />
        </>
      ) : null}
    </section>
  );
}

/** PRV-23 Service editor (owner). */
export default function ServiceEditorPage() {
  const { serviceId = "new" } = useParams();
  return <BusinessGate ownerOnly>{(b) => <Editor providerId={b.provider.id} serviceId={serviceId} />}</BusinessGate>;
}
