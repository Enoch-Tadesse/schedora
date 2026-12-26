import { useCallback, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, Navigate, useLocation, useNavigate } from "react-router-dom";

import { Notice } from "../../components/Notice";
import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { Field, SelectField, TextAreaField } from "../../components/Field";
import { QueryView } from "../../components/QueryView";
import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { ApiError } from "../../lib/api";
import { formatDate, formatTimeRange } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { describeWriteError, rewordError } from "../../lib/outcomes";
import type { Staff } from "../../lib/providerApi";
import { scheduleApi, type AffectedBooking, type SchedulePreview, type ScheduleResolution } from "../../lib/scheduleApi";
import { staffForAll } from "../../lib/visit";
import { localDate } from "../booking/choices";
import { BusinessGate } from "../provider/BusinessGate";
import { providerKeys, useServices, useStaff } from "../provider/business";
import { localTime, zonedInstant } from "../provider/calendar";
import { fieldText } from "../provider/useWrite";
import { markApplied, wasApplied, type Draft } from "./draft";
import { affectedReasons } from "./text";

interface Choice {
  action: ScheduleResolution["action"] | "";
  staffId: string;
  date: string;
  time: string;
  reason: string;
}

/** The first replacement is chosen already (TSP §5.10). */
function firstChoice(b: AffectedBooking, zone: string): Choice {
  const candidate = b.replacement_candidates[0];
  return {
    action: candidate ? "reassign" : b.movable ? "" : "cancel",
    staffId: candidate?.staff_id ?? "",
    date: localDate(new Date(b.appointment.start), zone),
    time: localTime(Date.parse(b.appointment.start), zone),
    reason: "",
  };
}

const keepsStaff = (b: AffectedBooking) => b.reason === "outside_hours" || b.reason === "time_off";

function problemsOf(b: AffectedBooking, c: Choice): Partial<Record<keyof Choice, string>> {
  const problems: Partial<Record<keyof Choice, string>> = {};
  if (!c.action) problems.action = "Required";
  if (c.action !== "cancel" && c.action !== "" && !c.staffId && !(c.action === "reschedule" && keepsStaff(b))) problems.staffId = "Required";
  if (c.action === "reschedule" && !c.date) problems.date = "Required";
  if (c.action === "reschedule" && !c.time) problems.time = "Required";
  if (c.action === "cancel" && !c.reason.trim()) problems.reason = "Required";
  return problems;
}

/** What the server says about the fields of one resolution, by control. */
function refusedFields(fields: Record<string, string>): Partial<Record<keyof Choice, string>> {
  return Object.fromEntries(
    Object.entries(fields).map(([field, text]) => {
      const name = field.slice(field.lastIndexOf(".") + 1);
      return [name === "start" ? "time" : name === "staff_id" ? "staffId" : name, fieldText(text)];
    }),
  );
}

function toResolution(b: AffectedBooking, c: Choice, zone: string): ScheduleResolution {
  return {
    booking_id: b.booking_id,
    expected_version: b.version,
    action: c.action === "" ? "cancel" : c.action,
    ...(c.action !== "cancel" && c.staffId ? { staff_id: c.staffId } : {}),
    ...(c.action === "reschedule" ? { start: new Date(zonedInstant(c.date, c.time, zone)).toISOString() } : {}),
    ...(c.reason.trim() ? { reason: c.reason.trim() } : {}),
  };
}

function AffectedCard({
  booking: b,
  zone,
  choice,
  problems,
  error,
  others,
  onChange,
}: {
  booking: AffectedBooking;
  zone: string;
  choice: Choice;
  problems: Partial<Record<keyof Choice, string>>;
  error?: string;
  others: Staff[];
  onChange: (patch: Partial<Choice>) => void;
}) {
  const pending = b.status === "pending";
  const title = `${b.attendee_first_name}, ${b.service_name}`;
  return (
    <li className="card stack" aria-label={title}>
      <div>
        <h2>{title}</h2>
        <p>
          {formatDate(b.appointment.start, zone, "short")}, {formatTimeRange(b.appointment.start, b.appointment.end, zone)}
        </p>
        <p className="small muted">{affectedReasons[b.reason]}</p>
      </div>
      {error ? (
        <Notice tone="danger" role="alert">
          {error}
        </Notice>
      ) : null}
      {b.movable ? (
        <SelectField
          label={messages.resolveWith}
          value={choice.action}
          error={problems.action}
          onChange={(e) => {
            const action = e.target.value as Choice["action"];
            onChange({ action, staffId: action === "reassign" ? (b.replacement_candidates[0]?.staff_id ?? "") : "" });
          }}
        >
          <option value="">{messages.chooseOne}</option>
          {b.replacement_candidates.length > 0 ? <option value="reassign">{messages.giveToOther}</option> : null}
          <option value="reschedule">{messages.moveToOther}</option>
          <option value="cancel">{messages.cancelIt}</option>
        </SelectField>
      ) : (
        <p>
          <strong>{pending ? messages.declineIt : messages.cancelIt}.</strong> {pending ? messages.onlyDecline : messages.onlyCancel}
        </p>
      )}
      {choice.action === "reassign" ? (
        <SelectField label={messages.giveTo} value={choice.staffId} error={problems.staffId} onChange={(e) => onChange({ staffId: e.target.value })}>
          {b.replacement_candidates.map((s) => (
            <option key={s.staff_id} value={s.staff_id}>
              {s.display_name}
            </option>
          ))}
        </SelectField>
      ) : null}
      {choice.action === "reschedule" ? (
        <>
          <div className="field-pair">
            <Field label="Date" type="date" value={choice.date} error={problems.date} onChange={(e) => onChange({ date: e.target.value })} />
            <Field label="Time" type="time" step={300} value={choice.time} error={problems.time} onChange={(e) => onChange({ time: e.target.value })} />
          </div>
          <SelectField label="Staff" value={choice.staffId} error={problems.staffId} onChange={(e) => onChange({ staffId: e.target.value })}>
            <option value="">{keepsStaff(b) ? messages.sameStaff : messages.chooseOne}</option>
            {others.map((s) => (
              <option key={s.id} value={s.id}>
                {s.display_name}
              </option>
            ))}
          </SelectField>
        </>
      ) : null}
      {choice.action ? (
        <TextAreaField label={messages.tellCustomer} maxLength={500} value={choice.reason} error={problems.reason} onChange={(e) => onChange({ reason: e.target.value })} />
      ) : null}
    </li>
  );
}

const choiceKey = (b: AffectedBooking) => `${b.booking_id}:${b.version}`;

function ReviewForm({ draft, preview, reload }: { draft: Draft; preview: SchedulePreview; reload: () => Promise<unknown> }) {
  const { providerId } = draft;
  const zone = preview.time_zone;
  const { affected } = preview;
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const team = useStaff(providerId, affected.length > 0);
  const services = useServices(providerId);
  // Keyed by version: what was decided about a booking that changed is asked again.
  const [choices, setChoices] = useState<Record<string, Choice>>({});
  const [tried, setTried] = useState(false);
  const [refused, setRefused] = useState<{ bookingId: string; message: string; fields: Record<string, string> } | null>(null);
  useLeaveConfirmation(Object.keys(choices).length > 0);
  const choiceOf = (b: AffectedBooking) => choices[choiceKey(b)] ?? firstChoice(b, zone);

  const send = useCallback(
    async (key: string, hash: string, resolutions: ScheduleResolution[]) => {
      try {
        return await scheduleApi.apply(providerId, { changes: draft.changes, preview_hash: hash, resolutions }, key);
      } catch (error) {
        const known = rewordError(error, {
          SCHEDULE_PREVIEW_STALE: messages.previewStale,
          SLOT_UNAVAILABLE: messages.timeTaken,
          ATTENDEE_OVERLAP: messages.personBusy,
          OUTSIDE_WORKING_HOURS: messages.outsideWorkingHours,
          STAFF_NOT_ELIGIBLE: messages.staffNotEligible,
          INVALID_TRANSITION: messages.cannotChange,
          BOOKING_CHANGED: messages.bookingChanged,
        });
        if (error instanceof ApiError) {
          const about = error.details?.["booking_id"];
          if (typeof about === "string") {
            setRefused({ bookingId: about, message: known instanceof Error ? known.message : "", fields: describeWriteError(error).fields ?? {} });
          }
          if (error.code === "SCHEDULE_PREVIEW_STALE") {
            showMessage(messages.previewStale);
            await reload();
          }
        }
        throw known;
      }
    },
    [providerId, draft.changes, reload, showMessage],
  );
  const action = useIdempotentAction(send);

  const apply = async () => {
    setTried(true);
    setRefused(null);
    if (affected.some((b) => Object.keys(problemsOf(b, choiceOf(b))).length > 0)) {
      return;
    }
    const done = await action.run(preview.preview_hash, affected.map((b) => toResolution(b, choiceOf(b), zone)));
    if (done) {
      markApplied(draft.id);
      navigate(draft.back, { replace: true });
      showMessage(messages.changesApplied);
      // Not the preview: its change is no longer one.
      void queryClient.invalidateQueries({ queryKey: providerKeys.all(providerId), predicate: (q) => q.queryKey[2] !== "schedule-preview" });
    }
  };

  const fields = Object.values(action.failure?.fields ?? {});
  return (
    <div className="stack">
      <p>
        {affected.length === 0
          ? messages.nobodyAffected
          : affected.length === 1
            ? messages.oneAffected
            : fillMessage(messages.manyAffected, { count: affected.length })}
      </p>
      {affected.length > 0 ? <Notice tone="info">{messages.customersToldFree}</Notice> : null}
      <ul className="plain-list stack">
        {affected.map((b) => {
          const eligible = staffForAll(services.data, [b.service_id, ...(b.added_service_ids ?? [])]);
          return (
            <AffectedCard
              key={choiceKey(b)}
              booking={b}
              zone={zone}
              choice={choiceOf(b)}
              problems={{ ...(refused?.bookingId === b.booking_id ? refusedFields(refused.fields) : {}), ...(tried ? problemsOf(b, choiceOf(b)) : {}) }}
              error={refused?.bookingId === b.booking_id ? refused.message : undefined}
              others={(team.data ?? []).filter((s) => s.id !== b.staff_id && eligible.includes(s.id))}
              onChange={(patch) => {
                action.reset();
                setRefused(null);
                setChoices((all) => ({ ...all, [choiceKey(b)]: { ...choiceOf(b), ...patch } }));
              }}
            />
          );
        })}
      </ul>
      {refused ? null : <ActionError failure={action.failure} retryIn={action.retryIn} />}
      {refused === null && fields.length > 0 ? <p className="small">{fields.map(fieldText).join(". ")}</p> : null}
      <div className="cluster">
        <Button loading={action.pending} disabled={!action.canRun || wasApplied(draft.id)} onClick={() => void apply()}>
          {messages.applyChanges}
        </Button>
        <Button variant="secondary" onClick={() => navigate(-1)}>
          {messages.backToEdit}
        </Button>
      </div>
    </div>
  );
}

function Review({ draft }: { draft: Draft }) {
  const query = useQuery({
    queryKey: ["provider", draft.providerId, "schedule-preview", draft.id],
    queryFn: () => scheduleApi.preview(draft.providerId, draft.changes),
    staleTime: Infinity,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
  const { refetch } = query;
  return (
    <section className="page page--narrow">
      <header className="page__header">
        <h1>{messages.reviewChanges}</h1>
        {draft.summary.map((line) => (
          <p key={line}>{line}</p>
        ))}
      </header>
      <QueryView query={query} home={draft.back}>
        {(preview) => <ReviewForm draft={draft} preview={preview} reload={refetch} />}
      </QueryView>
      {query.isError ? (
        <p>
          {Object.values(describeWriteError(query.error).fields ?? {}).map((text) => (
            <span key={text}>{fieldText(text)}. </span>
          ))}
          <Link to={draft.back}>{messages.goBack}</Link>
        </p>
      ) : null}
    </section>
  );
}

/** PRV-21 Review changes: what a change does to bookings, before it is applied. */
export default function ReviewChangesPage() {
  const draft = useLocation().state as Draft | null;
  return (
    <BusinessGate>
      {(b) =>
        !draft?.changes || draft.providerId !== b.provider.id || b.role === "staff" || wasApplied(draft.id) ? (
          <Navigate to="/business/schedules" replace />
        ) : (
          <Review key={draft.id} draft={draft} />
        )
      }
    </BusinessGate>
  );
}
