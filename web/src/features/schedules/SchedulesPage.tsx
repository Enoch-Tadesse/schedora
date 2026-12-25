import { useQueryClient } from "@tanstack/react-query";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";

import { useConnectivity } from "../../app/contexts";
import { Button } from "../../components/Button";
import { SelectField } from "../../components/Field";
import { QueryView } from "../../components/QueryView";
import type { Membership } from "../../lib/api";
import { messages } from "../../lib/messages";
import type { Staff } from "../../lib/providerApi";
import type { Schedule, ScheduleChange, TimeOff } from "../../lib/scheduleApi";
import { BusinessGate } from "../provider/BusinessGate";
import { useStaff } from "../provider/business";
import { zonedInstant } from "../provider/calendar";
import { BreaksDrawer } from "./BreaksDrawer";
import { newDraft, REVIEW_PATH, wasApplied, type Editor, type SchedulesState } from "./draft";
import { HoursDrawer } from "./HoursDrawer";
import { dateText, kindLabels, ofName, spanText } from "./text";
import { localSpan, startValues } from "./timeOff";
import { TimeOffDrawer } from "./TimeOffDrawer";
import { useSchedule } from "./useSchedule";
import { overnight, patterns, toIntervals, weekdays, type Pattern } from "./week";

interface Editing {
  /** Undefined where the role may not edit, and while offline. */
  open?: (editor: Editor) => void;
  removeTimeOff?: (t: TimeOff, zone: string, name: string) => void;
}

const clockRange = (r: { start_local: string; end_local: string }) => `${r.start_local} – ${r.end_local}`;

function WeekList({ pattern, staffId, owner, open }: { pattern: Pattern; staffId: string; owner: boolean; open: Editing["open"] }) {
  return (
    <ul className="list">
      {pattern.rules.map((r) => (
        <li key={r.id} className="list__row week-row">
          <span className="list__main">
            <strong>{weekdays[r.weekday]}</strong>
            <span className="tabular">
              {clockRange(r)}
              {overnight({ start: r.start_local, end: r.end_local }) ? <span className="small muted"> {messages.endsNextDay}</span> : null}
            </span>
            {r.breaks.map((b) => (
              <span key={b.id} className="small muted tabular">
                {messages.breakAt.replace("{time}", clockRange(b))}
              </span>
            ))}
          </span>
          {owner && open && staffId ? (
            <Button
              variant="quiet"
              aria-label={`${messages.editBreaks}, ${weekdays[r.weekday]} ${r.start_local}`}
              onClick={() => open({ kind: "breaks", staffId, ruleId: r.id })}
            >
              {messages.editBreaks}
            </Button>
          ) : null}
        </li>
      ))}
    </ul>
  );
}

function CalendarCard({ schedule, staffId, name, owner, desk, on }: { schedule: Schedule; staffId: string; name: string; owner: boolean; desk: boolean; on: Editing }) {
  const weeks = patterns(schedule);
  const empty = staffId ? messages.noWorkingHours : messages.noOpeningHours;
  // A staff schedule repeats what closes the whole business; the first card shows that.
  const off = schedule.time_off.filter((t) => (t.staff_id ?? "") === staffId);
  const { open, removeTimeOff } = on;
  return (
    <section className="card stack" aria-label={name}>
      <h2>{name}</h2>
      {weeks.map((w, i) => (
        <div key={w.from} className="stack">
          {i > 0 ? <h3>{messages.hoursFrom.replace("{date}", dateText(w.from))}</h3> : null}
          {w.rules.length > 0 ? <WeekList pattern={w} staffId={staffId} owner={owner} open={open} /> : <p className="muted">{empty}</p>}
        </div>
      ))}
      <h3>{messages.timeOff}</h3>
      {off.length === 0 ? <p className="muted">{messages.nothingPlanned}</p> : null}
      <ul className="list">
        {off.map((t) => (
          <li key={t.id} className="list__row">
            <span className="list__main">
              <strong>{kindLabels[t.kind]}</strong>
              <span>{spanText(t.during, schedule.time_zone)}</span>
              {t.reason ? <span className="small muted">{t.reason}</span> : null}
            </span>
            {removeTimeOff && t.kind !== "holiday" && (owner || t.kind === "manual_block") ? (
              <Button
                variant="quiet"
                aria-label={`${messages.remove}, ${kindLabels[t.kind]}, ${spanText(t.during, schedule.time_zone)}`}
                onClick={() => removeTimeOff(t, schedule.time_zone, name)}
              >
                {messages.remove}
              </Button>
            ) : null}
          </li>
        ))}
      </ul>
      {open && desk ? (
        <div className="cluster">
          {owner ? (
            <Button variant="secondary" aria-label={`${messages.editHours}, ${name}`} onClick={() => open({ kind: "hours", staffId })}>
              {messages.editHours}
            </Button>
          ) : null}
          <Button variant="secondary" aria-label={`${owner ? messages.addTimeOff : messages.addBlock}, ${name}`} onClick={() => open({ kind: "time-off", staffId })}>
            {owner ? messages.addTimeOff : messages.addBlock}
          </Button>
        </div>
      ) : null}
    </section>
  );
}

function CalendarSection({ providerId, staffId, name, ...rest }: { providerId: string; staffId: string; name: string; owner: boolean; desk: boolean; on: Editing }) {
  const query = useSchedule(providerId, staffId);
  return <QueryView query={query}>{(schedule) => <CalendarCard schedule={schedule} staffId={staffId} name={name} {...rest} />}</QueryView>;
}

/** The open editor, filled with what the calendar holds or with what was typed before the review. */
function OpenEditor({
  providerId,
  editor,
  name,
  staff,
  owner,
  review,
  onClose,
}: {
  providerId: string;
  editor: Editor;
  name: string;
  staff: Staff[];
  owner: boolean;
  review: (editor: Editor, change: ScheduleChange, summary: string) => void;
  onClose: () => void;
}) {
  const query = useSchedule(providerId, editor.staffId);
  const schedule = query.data;
  if (!schedule) {
    return null;
  }
  const zone = schedule.time_zone;
  const staff_id = editor.staffId || null;
  const current = patterns(schedule);

  if (editor.kind === "hours") {
    return (
      <HoursDrawer
        title={staff_id ? ofName(messages.hoursOf, name) : messages.openingHours}
        today={schedule.from_date}
        initial={{ from: editor.from ?? schedule.from_date, rules: editor.rules ?? toIntervals(current[0]) }}
        onClose={onClose}
        onReview={(from, rules) =>
          review(
            { ...editor, from, rules },
            {
              type: "set_weekly_hours",
              staff_id,
              effective_from: from,
              rules: rules.map((r) => ({ weekday: r.weekday, start_local: r.start, end_local: r.end })),
            },
            ofName(rules.length > 0 ? messages.hoursChange : messages.hoursGone, name, { date: dateText(from) }),
          )
        }
      />
    );
  }
  if (editor.kind === "breaks") {
    const rule = current.flatMap((p) => p.rules).find((r) => r.id === editor.ruleId);
    if (!rule) {
      return null;
    }
    const span = { weekday: rule.weekday, start: rule.start_local, end: rule.end_local };
    return (
      <BreaksDrawer
        name={name}
        rule={span}
        initial={editor.breaks ?? rule.breaks.map((b) => ({ weekday: rule.weekday, start: b.start_local, end: b.end_local }))}
        onClose={onClose}
        onReview={(breaks) =>
          review(
            { ...editor, breaks },
            { type: "set_breaks", staff_id, rule_id: rule.id, breaks: breaks.map((b) => ({ start_local: b.start, end_local: b.end })) },
            ofName(messages.breaksChange, name, { day: weekdays[rule.weekday] ?? "", time: clockRange(rule) }),
          )
        }
      />
    );
  }
  return (
    <TimeOffDrawer
      staff={staff}
      owner={owner}
      absent={editor.absent ?? false}
      initial={editor.values ?? startValues(editor.staffId, editor.absent ?? false, owner, zone, Date.now())}
      onClose={onClose}
      onReview={(values) => {
        const span = localSpan(values);
        const instant = (local: string) => new Date(zonedInstant(local.slice(0, 10), local.slice(11), zone)).toISOString();
        const who = staff.find((s) => s.id === values.staffId)?.display_name ?? messages.wholeBusiness;
        review(
          { ...editor, values },
          {
            type: "add_time_off",
            staff_id: values.staffId || null,
            kind: values.kind,
            local_start: span.start,
            local_end: span.end,
            ...(values.reason.trim() ? { reason: values.reason.trim() } : {}),
          },
          ofName(messages.timeOffChange, who, {
            kind: kindLabels[values.kind],
            time: spanText({ start: instant(span.start), end: instant(span.end) }, zone),
          }),
        );
      }}
    />
  );
}

function SchedulesScreen({ business }: { business: Membership }) {
  const providerId = business.provider.id;
  const owner = business.role === "owner";
  const desk = business.role !== "staff";
  const { writesDisabled } = useConnectivity();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const staff = useStaff(providerId);

  const state = location.state as SchedulesState | null;
  const editor = desk && !wasApplied(state?.draftId) ? state?.editor : undefined;
  const here = `/business/schedules${location.search}`;
  const show = (next: SchedulesState | null) => navigate(here, { replace: true, state: next });

  const review = (next: Editor | undefined, change: ScheduleChange, summary: string) => {
    const draft = newDraft({ providerId, summary: [summary], changes: [change], back: here });
    // This entry keeps the editor for Back; the review gets its own.
    if (next) {
      show({ editor: next, draftId: draft.id });
    }
    queryClient.removeQueries({ queryKey: ["provider", providerId, "schedule-preview"] });
    navigate(REVIEW_PATH, { state: draft });
  };
  const on: Editing = writesDisabled
    ? {}
    : {
        open: (e) => void show({ editor: e }),
        removeTimeOff: desk
          ? (t, zone, name) =>
              review(
                undefined,
                { type: "remove_time_off", time_off_id: t.id },
                ofName(messages.timeOffEnds, name, { kind: kindLabels[t.kind], time: spanText(t.during, zone) }),
              )
          : undefined,
      };

  return (
    <section className="page">
      <header className="page__header">
        <h1>Schedules</h1>
      </header>
      <QueryView query={staff}>
        {(all) => {
          const chosen = desk ? (params.get("staff") ?? "") : (business.staff_id ?? "");
          const shown = chosen ? all.filter((s) => s.id === chosen) : all;
          const nameOf = (id: string) => all.find((s) => s.id === id)?.display_name ?? messages.wholeBusiness;
          return (
            <>
              {desk && all.length > 1 ? (
                <SelectField className="sm:max-w-xs" label="Staff" value={chosen} onChange={(e) => setParams(e.target.value ? { staff: e.target.value } : {}, { replace: true })}>
                  <option value="">{messages.allStaff}</option>
                  {all.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.display_name}
                    </option>
                  ))}
                </SelectField>
              ) : null}
              <div className="columns columns--wide">
                <CalendarSection providerId={providerId} staffId="" name={messages.openingHours} owner={owner} desk={desk} on={on} />
                {all.length === 0 ? <p className="muted">{messages.noStaffYet}</p> : null}
                {shown.map((s) => (
                  <CalendarSection key={s.id} providerId={providerId} staffId={s.id} name={s.display_name} owner={owner} desk={desk} on={on} />
                ))}
                {editor ? (
                  <OpenEditor
                    key={`${editor.kind} ${editor.staffId}`}
                    providerId={providerId}
                    editor={editor}
                    name={nameOf(editor.staffId)}
                    staff={all}
                    owner={owner}
                    review={review}
                    onClose={() => void show(null)}
                  />
                ) : null}
              </div>
            </>
          );
        }}
      </QueryView>
    </section>
  );
}

/** PRV-17 Schedules: owners edit, receptionists block, staff read their own. */
export default function SchedulesPage() {
  return <BusinessGate>{(b) => <SchedulesScreen key={b.provider.id} business={b} />}</BusinessGate>;
}
