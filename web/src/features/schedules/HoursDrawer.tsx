import { useRef, useState, type FormEvent } from "react";

import { useConnectivity } from "../../app/contexts";
import { Button } from "../../components/Button";
import { Field } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { useFocusFirstError } from "../../hooks/useFocusFirstError";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { messages } from "../../lib/messages";
import { overnight, weekdays, weekProblems, type Interval } from "./week";

interface Row extends Interval {
  key: number;
}

/** PRV-18 Edit weekly hours: any number of intervals per weekday. */
export function HoursDrawer({
  title,
  today,
  initial,
  onReview,
  onClose,
}: {
  title: string;
  today: string;
  initial: { from: string; rules: Interval[] };
  onReview: (from: string, rules: Interval[]) => void;
  onClose: () => void;
}) {
  const [from, setFrom] = useState(initial.from);
  const [rows, setRows] = useState<Row[]>(() => initial.rules.map((r, key) => ({ ...r, key })));
  const nextKey = useRef(initial.rules.length);
  const { writesDisabled } = useConnectivity();
  const [tried, setTried] = useState(0);
  const [touched, setTouched] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  useFocusFirstError(form, tried);
  useLeaveConfirmation(touched);

  const late = from >= today;
  const problems = tried > 0 ? weekProblems(rows) : {};
  const change = (apply: (rows: Row[]) => Row[]) => {
    setTouched(true);
    setRows(apply);
  };
  const set = (key: number, patch: Partial<Interval>) => change((all) => all.map((r) => (r.key === key ? { ...r, ...patch } : r)));
  const add = (weekday: number) => change((all) => [...all, { weekday, start: "09:00", end: "17:00", key: nextKey.current++ }]);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!late || Object.keys(weekProblems(rows)).length > 0) {
      setTried((n) => n + 1);
      return;
    }
    onReview(from, rows.map(({ weekday, start, end }) => ({ weekday, start, end })));
  };

  return (
    <Modal title={title} variant="drawer" onClose={onClose}>
      <form ref={form} className="stack" noValidate onSubmit={submit}>
        <Field
          label={messages.startsOn}
          type="date"
          min={today}
          value={from}
          hint={messages.replacesHours}
          error={tried > 0 && !late ? messages.dateTodayOrLater : undefined}
          onChange={(e) => {
            setTouched(true);
            setFrom(e.target.value);
          }}
        />
        {weekdays.map((day, weekday) => (
          <fieldset key={day} className="day-hours">
            <legend>{day}</legend>
            {rows.map((r, n) =>
              r.weekday === weekday ? (
                <div key={r.key} className="time-row">
                  <Field label={messages.startTime} type="time" step={300} value={r.start} error={problems[n]} onChange={(e) => set(r.key, { start: e.target.value })} />
                  <Field
                    label={messages.endTime}
                    type="time"
                    step={300}
                    value={r.end}
                    hint={overnight(r) ? messages.endsNextDay : undefined}
                    onChange={(e) => set(r.key, { end: e.target.value })}
                  />
                  <Button variant="quiet" aria-label={`${messages.remove}, ${day} ${r.start}`} onClick={() => change((all) => all.filter((x) => x.key !== r.key))}>
                    {messages.remove}
                  </Button>
                </div>
              ) : null,
            )}
            <Button variant="quiet" aria-label={`${messages.addHours}, ${day}`} onClick={() => add(weekday)}>
              {messages.addHours}
            </Button>
          </fieldset>
        ))}
        <div className="cluster">
          <Button type="submit" disabled={writesDisabled}>{messages.reviewChanges}</Button>
          <Button variant="secondary" onClick={onClose}>
            {messages.close}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
