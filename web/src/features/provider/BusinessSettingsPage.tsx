import { useRef, useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";

import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { Field, SelectField, TextAreaField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { QueryView } from "../../components/QueryView";
import { useFocusFirstError } from "../../hooks/useFocusFirstError";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { categoryLabels } from "../../lib/categories";
import { messages } from "../../lib/messages";
import { providerApi, type Provider, type UpdateProviderRequest } from "../../lib/providerApi";
import { BusinessGate } from "./BusinessGate";
import { providerKeys, toInt, useProvider } from "./business";
import { PhotoSection } from "./PhotoSection";
import { useWrite } from "./useWrite";

interface Draft {
  name: string;
  category: string;
  description: string;
  phone: string;
  lat: string;
  lng: string;
  landmark: string;
  subCity: string;
  woreda: string;
  paymentInstructions: string;
  bookingMode: string;
  responseWindow: string;
  approvalCutoff: string;
  depositWindow: string;
  minNotice: string;
  maxAdvance: string;
  grace: string;
  maxFuture: string;
}

function draftOf(p: Provider): Draft {
  return {
    name: p.name,
    category: p.category,
    description: p.description ?? "",
    phone: p.business_phone_e164,
    lat: String(p.location.lat),
    lng: String(p.location.lng),
    landmark: p.landmark,
    subCity: p.sub_city,
    woreda: p.woreda ?? "",
    paymentInstructions: p.payment_instructions ?? "",
    bookingMode: p.booking_mode,
    responseWindow: String(p.response_window_minutes),
    approvalCutoff: String(p.approval_cutoff_minutes),
    depositWindow: String(p.deposit_window_minutes),
    minNotice: String(p.min_notice_minutes),
    maxAdvance: String(p.max_advance_days),
    grace: String(p.grace_minutes),
    maxFuture: String(p.max_future_bookings_per_customer),
  };
}

const numberFields: Array<[keyof Draft, keyof UpdateProviderRequest]> = [
  ["responseWindow", "response_window_minutes"],
  ["approvalCutoff", "approval_cutoff_minutes"],
  ["depositWindow", "deposit_window_minutes"],
  ["minNotice", "min_notice_minutes"],
  ["maxAdvance", "max_advance_days"],
  ["grace", "grace_minutes"],
  ["maxFuture", "max_future_bookings_per_customer"],
];

/** Only the changed fields go to PATCH; the server validates ranges and platform limits. */
function patchOf(before: Draft, after: Draft): { body: UpdateProviderRequest; problems: Record<string, string>; moved: boolean } {
  const body: Record<string, unknown> = {};
  const problems: Record<string, string> = {};
  const text = (k: keyof Draft, field: keyof UpdateProviderRequest, nullable = false) => {
    if (before[k] !== after[k]) {
      const v = after[k].trim();
      body[field] = nullable && v === "" ? null : v;
    }
  };
  text("name", "name");
  text("category", "category");
  text("description", "description", true);
  text("phone", "business_phone_e164");
  text("landmark", "landmark");
  text("subCity", "sub_city");
  text("woreda", "woreda", true);
  text("paymentInstructions", "payment_instructions", true);
  text("bookingMode", "booking_mode");
  for (const [k, field] of numberFields) {
    if (before[k] !== after[k]) {
      const n = toInt(after[k]);
      if (n === null) problems[field] = "Enter a whole number";
      else body[field] = n;
    }
  }
  const moved = before.lat !== after.lat || before.lng !== after.lng;
  if (moved) {
    const lat = Number(after.lat);
    const lng = Number(after.lng);
    if (!Number.isFinite(lat) || !Number.isFinite(lng) || after.lat.trim() === "" || after.lng.trim() === "") {
      problems.location = messages.locationNeeded;
    } else {
      body.location = { lat, lng };
    }
  }
  return { body: body as UpdateProviderRequest, problems, moved };
}

function SettingsForm({ provider }: { provider: Provider }) {
  const initial = useRef(draftOf(provider));
  const [draft, setDraft] = useState<Draft>(initial.current);
  const [confirmMove, setConfirmMove] = useState(false);
  const write = useWrite();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const form = useRef<HTMLFormElement>(null);
  useFocusFirstError(form, write.attempt);
  const { body, problems, moved } = patchOf(initial.current, draft);
  const dirty = Object.keys(body).length > 0 || Object.keys(problems).length > 0;
  useLeaveConfirmation(dirty && !write.pending);
  const set = (patch: Partial<Draft>) => setDraft((d) => ({ ...d, ...patch }));

  const save = async () => {
    setConfirmMove(false);
    const saved = await write.run(() => providerApi.update(provider.id, body));
    if (saved) {
      initial.current = draftOf(saved);
      setDraft(initial.current);
      queryClient.setQueryData(providerKeys.provider(provider.id), saved);
      await queryClient.invalidateQueries({ queryKey: providerKeys.all(provider.id) });
      showMessage(messages.saved);
    }
  };

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (Object.keys(problems).length > 0) {
      write.setFieldErrors(problems);
      return;
    }
    // A location change warns first (UFS PRV-38).
    if (moved) {
      setConfirmMove(true);
      return;
    }
    void save();
  };

  const err = write.fieldError;
  const num = (label: string, key: keyof Draft, field: string, hint?: string) => (
    <Field
      label={label}
      hint={hint}
      inputMode="numeric"
      className="tabular"
      value={draft[key]}
      error={err(field)}
      onChange={(e) => set({ [key]: e.target.value } as Partial<Draft>)}
    />
  );

  return (
    <form ref={form} className="stack gap-5" noValidate onSubmit={onSubmit}>
      <section className="card stack" aria-labelledby="profile-heading">
        <h2 id="profile-heading">Profile</h2>
        <Field label="Business name" value={draft.name} maxLength={100} error={err("name")} onChange={(e) => set({ name: e.target.value })} />
        <SelectField label="Category" value={draft.category} error={err("category")} onChange={(e) => set({ category: e.target.value })}>
          {Object.entries(categoryLabels).map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </SelectField>
        <TextAreaField
          label="Description (optional)"
          value={draft.description}
          maxLength={1000}
          error={err("description")}
          onChange={(e) => set({ description: e.target.value })}
        />
        <Field
          label="Business phone"
          inputMode="tel"
          className="tabular"
          value={draft.phone}
          error={err("business_phone_e164")}
          onChange={(e) => set({ phone: e.target.value })}
        />
        <div className="field-pair">
          <Field label="Latitude" inputMode="decimal" className="tabular" value={draft.lat} onChange={(e) => set({ lat: e.target.value })} />
          <Field label="Longitude" inputMode="decimal" className="tabular" value={draft.lng} onChange={(e) => set({ lng: e.target.value })} />
        </div>
        {err("location") ? <p className="field__error">{err("location")}</p> : null}
        <Field label="Landmark directions" value={draft.landmark} maxLength={200} error={err("landmark")} onChange={(e) => set({ landmark: e.target.value })} />
        <div className="field-pair">
          <Field label="Sub-city" value={draft.subCity} maxLength={80} error={err("sub_city")} onChange={(e) => set({ subCity: e.target.value })} />
          <Field label="Woreda (optional)" value={draft.woreda} maxLength={40} error={err("woreda")} onChange={(e) => set({ woreda: e.target.value })} />
        </div>
        <Field label="Region" value={provider.region} readOnly hint={messages.regionReadOnly} />
      </section>

      <section className="card stack" aria-labelledby="payment-heading">
        <h2 id="payment-heading">Payment instructions</h2>
        <TextAreaField
          label="How customers pay a deposit"
          hint="For example: send the deposit with telebirr to 0911 000 123 and keep the reference"
          value={draft.paymentInstructions}
          maxLength={500}
          error={err("payment_instructions")}
          onChange={(e) => set({ paymentInstructions: e.target.value })}
        />
      </section>

      <section className="card stack" aria-labelledby="rules-heading">
        <h2 id="rules-heading">Booking rules</h2>
        <SelectField label="Booking mode" value={draft.bookingMode} error={err("booking_mode")} onChange={(e) => set({ bookingMode: e.target.value })}>
          <option value="instant">Instant: bookings are confirmed right away</option>
          <option value="approval">Approval: you accept each request</option>
        </SelectField>
        <div className="field-pair items-end gap-y-4">
          {num("Response window (minutes)", "responseWindow", "response_window_minutes", "Time to answer a request, 15 to 1440")}
          {num("Approval cutoff (minutes before the start)", "approvalCutoff", "approval_cutoff_minutes", "15 to 720")}
          {num("Deposit window (minutes)", "depositWindow", "deposit_window_minutes", "Time a customer has to pay, 30 to 1440")}
          {num("Minimum notice (minutes)", "minNotice", "min_notice_minutes")}
          {num("Maximum advance (days)", "maxAdvance", "max_advance_days", "1 to 365")}
          {num("Grace period (minutes)", "grace", "grace_minutes", "How late a customer may arrive, 5 to 60")}
          {num("Upcoming bookings per customer", "maxFuture", "max_future_bookings_per_customer")}
        </div>
      </section>

      <ActionError failure={write.failure} />
      <div className="cluster">
        <Button type="submit" loading={write.pending} disabled={!write.canRun || !dirty}>
          Save
        </Button>
      </div>

      {confirmMove ? (
        <Modal title="Change the location?" onClose={() => setConfirmMove(false)}>
          <p>Customers with upcoming bookings will be told and can cancel for free.</p>
          <div className="cluster">
            <Button onClick={() => void save()}>Change location</Button>
            <Button variant="quiet" onClick={() => setConfirmMove(false)}>
              {messages.cancel}
            </Button>
          </div>
        </Modal>
      ) : null}
    </form>
  );
}

function Settings({ providerId }: { providerId: string }) {
  const provider = useProvider(providerId);
  return (
    <section className="page settings">
      <header className="page__header">
        <h1>Business settings</h1>
      </header>
      <QueryView query={provider} home="/business/calendar">
        {(p) => (
          <>
            <PhotoSection provider={p} />
            {/* A new photo must not throw away what was typed below. */}
            <SettingsForm key={JSON.stringify(draftOf(p))} provider={p} />
          </>
        )}
      </QueryView>
    </section>
  );
}

/** PRV-38 Business settings (owner). Holiday closures arrive with S19. */
export default function BusinessSettingsPage() {
  return <BusinessGate ownerOnly>{(b) => <Settings providerId={b.provider.id} />}</BusinessGate>;
}
