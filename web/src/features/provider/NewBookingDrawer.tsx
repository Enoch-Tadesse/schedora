import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";

import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { Field, SelectField, TextAreaField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import { useDebounced } from "../../hooks/useDebounced";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { ApiError } from "../../lib/api";
import { deskApi, type DeskAttendee, type DeskBookingRequest } from "../../lib/bookingApi";
import { formatMoney } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { rewordError } from "../../lib/outcomes";
import type { Service, Staff } from "../../lib/providerApi";
import { canJoin, serviceFields, staffForAll } from "../../lib/visit";
import { providerKeys, useServices } from "./business";
import { localTime, zonedInstant } from "./calendar";
import { fieldText } from "./useWrite";

export interface Prefill {
  date: string;
  /** HH:MM, or empty. */
  time: string;
  /** Empty: any available staff. */
  staffId: string;
}

/** HH:MM some minutes on, or unchanged when that would be another day. */
function later(date: string, time: string, minutes: number, zone: string): string {
  if (!date || !time || minutes === 0) {
    return time;
  }
  const moved = localTime(zonedInstant(date, time, zone) + minutes * 60_000, zone);
  return moved > time ? moved : time;
}

const digits = (text: string) => text.replace(/\D/g, "");
/** The national part, so 212 555… and +1 212 555… compare equal. */
const sameNumber = (a: string, b: string) => digits(a).slice(-10) === digits(b).slice(-10);

/** People this business has booked who match what is being typed. */
function useKnownPeople(providerId: string, name: string, phone: string): DeskAttendee[] {
  const typed = digits(phone).length >= 4 ? phone.trim() : name.trim();
  const q = useDebounced(typed);
  const query = useQuery({
    queryKey: ["provider", providerId, "attendees", q],
    queryFn: () => deskApi.attendees(providerId, q),
    enabled: q.length >= 2,
  });
  return q.length >= 2 && q === typed ? (query.data?.items ?? []) : [];
}

function Person({
  providerId,
  person,
  name,
  phone,
  nameError,
  phoneError,
  setName,
  setPhone,
  pick,
}: {
  providerId: string;
  person: DeskAttendee | null;
  name: string;
  phone: string;
  nameError?: string;
  phoneError?: string;
  setName: (v: string) => void;
  setPhone: (v: string) => void;
  pick: (p: DeskAttendee | null) => void;
}) {
  const known = useKnownPeople(providerId, name, phone);
  const nameInput = useRef<HTMLInputElement>(null);
  // The form can appear after the drawer has opened, once the services load.
  useEffect(() => nameInput.current?.focus(), []);
  if (person) {
    return (
      <div className="cluster">
        <p>
          <strong>{person.display_name}</strong>
          {person.phone_e164 ? <span className="muted"> {person.phone_e164}</span> : null}
        </p>
        <Button variant="secondary" onClick={() => pick(null)}>
          {messages.change}
        </Button>
      </div>
    );
  }
  const typedPhone = digits(phone).length >= 9;
  const samePhone = typedPhone ? known.filter((p) => p.phone_e164 && sameNumber(p.phone_e164, phone)) : [];
  const buttons = (people: DeskAttendee[]) => (
    <div className="cluster">
      {people.map((p) => (
        <Button key={p.id} variant="secondary" onClick={() => pick(p)}>
          {fillMessage(messages.usePerson, { name: p.display_name })}
          {p.phone_e164 ? `, ${p.phone_e164}` : ""}
        </Button>
      ))}
    </div>
  );
  return (
    <>
      <Field ref={nameInput} label="Name" autoComplete="off" maxLength={80} value={name} error={nameError} onChange={(e) => setName(e.target.value)} />
      <Field
        label="Phone (optional)"
        type="tel"
        autoComplete="off"
        maxLength={20}
        value={phone}
        error={phoneError}
        onChange={(e) => setPhone(e.target.value)}
      />
      {samePhone.length > 0 ? (
        <Notice tone="warning" role="status">
          <p>{messages.phoneExists}</p>
          {buttons(samePhone)}
        </Notice>
      ) : known.length > 0 ? (
        <section className="stack stack--tight" aria-label={messages.bookedBefore}>
          <p className="small muted">{messages.bookedBefore}</p>
          {buttons(known.slice(0, 4))}
        </section>
      ) : null}
    </>
  );
}

function BookingForm({
  providerId,
  zone,
  services,
  staff,
  prefill,
  onSaved,
  onDirty,
  onCancel,
}: {
  providerId: string;
  zone: string;
  services: Service[];
  staff: Staff[];
  prefill: Prefill;
  onSaved: (bookingId: string, date: string) => void;
  onDirty: () => void;
  onCancel: () => void;
}) {
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const [person, setPerson] = useState<DeskAttendee | null>(null);
  const [name, setName] = useState("");
  const [phone, setPhone] = useState("");
  const [serviceId, setServiceId] = useState(services.length === 1 ? (services[0]?.id ?? "") : "");
  const [addedIds, setAddedIds] = useState<string[]>([]);
  const [optionIds, setOptionIds] = useState<string[]>([]);
  const [staffId, setStaffId] = useState(prefill.staffId);
  const [date, setDate] = useState(prefill.date);
  const [typedTime, setTime] = useState<string | null>(null);
  const [afterHours, setAfterHours] = useState(false);
  const [reason, setReason] = useState("");
  const [problems, setProblems] = useState<Record<string, string>>({});

  const service = services.find((s) => s.id === serviceId);
  const visit = service ? [service, ...services.filter((s) => addedIds.includes(s.id))] : [];
  const joinable = service ? services.filter((s) => visit.includes(s) ? s !== service : canJoin(visit, s)) : [];
  // The free period starts where the previous booking lets go of the calendar;
  // the service may need time of its own before the appointment.
  const time = typedTime ?? later(prefill.date, prefill.time, Math.max(0, ...visit.map((s) => s.buffer_before_minutes ?? 0)), zone);
  const able = staffForAll(services, visit.map((s) => s.id));
  const eligible = staff.filter((s) => !service || able.includes(s.id));
  // A calendar that doesn't do the service leaves the choice open.
  const staffChoice = eligible.some((s) => s.id === staffId) ? staffId : "";
  const options = visit.flatMap((s) => s.options);
  const chosen = options.filter((o) => optionIds.includes(o.id));

  const send = useCallback(
    async (key: string, body: DeskBookingRequest) => {
      try {
        return await deskApi.create(providerId, body, key);
      } catch (error) {
        const code = error instanceof ApiError ? error.code : "";
        if (code === "OUTSIDE_WORKING_HOURS") {
          setAfterHours(true);
        }
        const field: Partial<Record<string, Record<string, string>>> = {
          STAFF_NOT_ELIGIBLE: { staff_id: messages.staffNotEligible },
          SERVICE_NOT_BOOKABLE: { service_id: messages.serviceNotBookable },
        };
        const fields = field[code];
        if (fields) {
          throw new ApiError(400, "VALIDATION_FAILED", messages.fixErrors, { fields });
        }
        throw rewordError(error, {
          SLOT_UNAVAILABLE: messages.timeTaken,
          ATTENDEE_OVERLAP: messages.personBusy,
          OUTSIDE_WORKING_HOURS: messages.reasonForAfterHours,
        });
      }
    },
    [providerId],
  );
  const action = useIdempotentAction(send);
  const errorOf = (field: string) => problems[field] ?? fieldText(action.failure?.fields?.[field]);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const missing: Record<string, string> = {};
    const need = (field: string, ok: boolean) => {
      if (!ok) {
        missing[field] = "Required";
      }
    };
    need("attendee.display_name", person !== null || name.trim() !== "");
    need("service_id", service !== undefined);
    need("start", date !== "");
    need("time", time !== "");
    need("override_reason", !afterHours || reason.trim() !== "");
    setProblems(missing);
    if (Object.keys(missing).length > 0) {
      return;
    }
    const done = await action.run({
      attendee: person
        ? { attendee_id: person.id }
        : { display_name: name.trim(), ...(phone.trim() ? { phone_e164: phone.trim() } : {}) },
      ...serviceFields(visit.map((s) => s.id)),
      option_ids: chosen.map((o) => o.id),
      ...(staffChoice ? { staff_id: staffChoice } : {}),
      start: new Date(zonedInstant(date, time, zone)).toISOString(),
      ...(afterHours ? { override_reason: reason.trim() } : {}),
    });
    if (done) {
      void queryClient.invalidateQueries({ queryKey: ["provider", providerId, "calendar"] });
      showMessage(done.duplicate_warning ? `${messages.booked}. ${messages.phoneExists}` : messages.booked);
      onSaved(done.booking.id, date);
    }
  };
  // A new time is judged again: it may be inside working hours.
  const retime = (apply: () => void) => {
    apply();
    setAfterHours(false);
  };

  return (
    <form className="stack" noValidate onSubmit={(e) => void submit(e)} onChange={onDirty}>
      <Person
        providerId={providerId}
        person={person}
        name={name}
        phone={phone}
        nameError={errorOf("attendee.display_name")}
        phoneError={errorOf("attendee.phone_e164")}
        setName={setName}
        setPhone={setPhone}
        pick={setPerson}
      />
      <SelectField
        label="Service"
        value={serviceId}
        error={errorOf("service_id")}
        onChange={(e) => {
          setServiceId(e.target.value);
          setAddedIds([]);
          setOptionIds([]);
        }}
      >
        <option value="">Choose a service</option>
        {services.map((s) => (
          <option key={s.id} value={s.id}>
            {s.name}
          </option>
        ))}
      </SelectField>
      {joinable.length > 0 ? (
        <fieldset className="choices">
          <legend>{messages.sameVisit}</legend>
          {joinable.map((s) => (
            <label key={s.id} className="check-row">
              <input
                type="checkbox"
                checked={addedIds.includes(s.id)}
                onChange={(e) => setAddedIds((ids) => (e.target.checked ? [...ids, s.id] : ids.filter((x) => x !== s.id)))}
              />
              <span>{s.name}</span>
            </label>
          ))}
        </fieldset>
      ) : null}
      {options.length > 0 ? (
        <fieldset className="choices">
          <legend>Options</legend>
          {options.map((o) => (
            <label key={o.id} className="check-row">
              <input
                type="checkbox"
                checked={optionIds.includes(o.id)}
                onChange={(e) => setOptionIds((ids) => (e.target.checked ? [...ids, o.id] : ids.filter((x) => x !== o.id)))}
              />
              <span>{o.name}</span>
            </label>
          ))}
        </fieldset>
      ) : null}
      {service ? (
        <p className="small muted">
          {visit.reduce((n, s) => n + s.duration_minutes, 0) + chosen.reduce((n, o) => n + o.extra_minutes, 0)} minutes,{" "}
          {formatMoney(
            visit.reduce((n, s) => n + s.price.amount_minor, 0) + chosen.reduce((n, o) => n + o.extra_price.amount_minor, 0),
            service.price.currency,
          )}
        </p>
      ) : null}
      <SelectField
        label="Staff"
        value={staffChoice}
        error={errorOf("staff_id")}
        onChange={(e) => retime(() => setStaffId(e.target.value))}
      >
        <option value="">{messages.anyStaff}</option>
        {eligible.map((s) => (
          <option key={s.id} value={s.id}>
            {s.display_name}
          </option>
        ))}
      </SelectField>
      <div className="field-pair">
        <Field label="Date" type="date" value={date} error={errorOf("start")} onChange={(e) => retime(() => setDate(e.target.value))} />
        <Field
          label="Time"
          type="time"
          step={300}
          value={time}
          error={errorOf("time")}
          onChange={(e) => retime(() => setTime(e.target.value))}
        />
      </div>
      <ActionError
        failure={action.failure}
        retryIn={action.retryIn}
        onRefresh={() => void queryClient.invalidateQueries({ queryKey: providerKeys.all(providerId) })}
      />
      {afterHours ? (
        <TextAreaField
          label={messages.afterHoursReason}
          maxLength={300}
          value={reason}
          error={errorOf("override_reason")}
          onChange={(e) => setReason(e.target.value)}
        />
      ) : null}
      <div className="cluster">
        <Button type="submit" loading={action.pending} disabled={!action.canRun}>
          {messages.save}
        </Button>
        <Button variant="secondary" onClick={onCancel}>
          {messages.cancel}
        </Button>
      </div>
    </form>
  );
}

/** PRV-06 New walk-in or phone booking. */
export function NewBookingDrawer({
  providerId,
  zone,
  staff,
  prefill,
  onSaved,
  onClose,
}: {
  providerId: string;
  zone: string;
  staff: Staff[];
  prefill: Prefill;
  onSaved: (bookingId: string, date: string) => void;
  onClose: () => void;
}) {
  const services = useServices(providerId);
  const [dirty, setDirty] = useState(false);
  const [leaving, setLeaving] = useState(false);
  useLeaveConfirmation(dirty);
  const close = () => (dirty ? setLeaving(true) : onClose());
  return (
    <>
      <Modal title={messages.newBooking} variant="drawer" onClose={close}>
        <QueryView query={services}>
          {(items) => (
            <BookingForm
              providerId={providerId}
              zone={zone}
              services={items}
              staff={staff}
              prefill={prefill}
              onSaved={onSaved}
              onDirty={() => setDirty(true)}
              onCancel={close}
            />
          )}
        </QueryView>
      </Modal>
      {leaving ? (
        <Modal title={messages.discardBooking} onClose={() => setLeaving(false)}>
          <div className="cluster">
            <Button variant="danger" onClick={onClose}>
              {messages.discard}
            </Button>
            <Button variant="secondary" onClick={() => setLeaving(false)}>
              {messages.keepEditing}
            </Button>
          </div>
        </Modal>
      ) : null}
    </>
  );
}
