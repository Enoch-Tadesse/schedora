import { useRef, useState, type FormEvent } from "react";

import { useConnectivity } from "../../app/contexts";
import { Button } from "../../components/Button";
import { Field } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { useFocusFirstError } from "../../hooks/useFocusFirstError";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { messages } from "../../lib/messages";
import { ofName } from "./text";
import { breakProblems, weekdays, type Interval } from "./week";

/** PRV-19 Edit breaks of one working interval. */
export function BreaksDrawer({
  name,
  rule,
  initial,
  onReview,
  onClose,
}: {
  name: string;
  rule: Interval;
  initial: Interval[];
  onReview: (breaks: Interval[]) => void;
  onClose: () => void;
}) {
  const [rows, setRows] = useState(() => initial.map((r, key) => ({ ...r, key })));
  const nextKey = useRef(initial.length);
  const { writesDisabled } = useConnectivity();
  const [tried, setTried] = useState(0);
  const [touched, setTouched] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  useFocusFirstError(form, tried);
  useLeaveConfirmation(touched);

  const problems = tried > 0 ? breakProblems(rule, rows) : {};
  const change = (apply: (all: typeof rows) => typeof rows) => {
    setTouched(true);
    setRows(apply);
  };
  const set = (key: number, patch: Partial<Interval>) => change((all) => all.map((r) => (r.key === key ? { ...r, ...patch } : r)));

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (Object.keys(breakProblems(rule, rows)).length > 0) {
      setTried((n) => n + 1);
      return;
    }
    onReview(rows.map(({ weekday, start, end }) => ({ weekday, start, end })));
  };

  return (
    <Modal title={ofName(messages.breaksOf, name)} variant="drawer" onClose={onClose}>
      <form ref={form} className="stack" noValidate onSubmit={submit}>
        <p>
          {weekdays[rule.weekday]}, <span className="tabular">{`${rule.start} – ${rule.end}`}</span>
        </p>
        {rows.map((r, n) => (
          <div key={r.key} className="time-row">
            <Field label={messages.startTime} type="time" step={300} value={r.start} error={problems[n]} onChange={(e) => set(r.key, { start: e.target.value })} />
            <Field label={messages.endTime} type="time" step={300} value={r.end} onChange={(e) => set(r.key, { end: e.target.value })} />
            <Button variant="quiet" aria-label={`${messages.remove}, ${r.start}`} onClick={() => change((all) => all.filter((x) => x.key !== r.key))}>
              {messages.remove}
            </Button>
          </div>
        ))}
        <div>
          <Button variant="quiet" onClick={() => change((all) => [...all, { weekday: rule.weekday, start: "", end: "", key: nextKey.current++ }])}>
            {messages.addBreak}
          </Button>
        </div>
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
