import { useState } from "react";
import { useQuery } from "@tanstack/react-query";

import { Button } from "../../components/Button";
import { SelectField } from "../../components/Field";
import { Notice } from "../../components/Notice";
import { NotFoundPage } from "../../components/StatusPages";
import { Skeleton } from "../../components/Skeleton";
import { ApiError } from "../../lib/api";
import { bookingApi, type ServiceSummary } from "../../lib/bookingApi";
import { formatDate, formatDateTime, formatTime } from "../../lib/format";
import { messages } from "../../lib/messages";
import type { StepProps } from "./BookingFlowPage";
import { addDays, localDate, RANGE_DAYS, rangeStart } from "./choices";
import { useFlowState } from "./useFinishFlow";

/** Noon UTC falls on the same calendar day in every zone the product serves. */
function dayLabel(date: string): string {
  return formatDate(`${date}T12:00:00Z`, "UTC", "short");
}

/** BKG-02 Choose staff and time. */
export function TimeStep({ page, choices, service, change, next }: StepProps & { service: ServiceSummary }) {
  const zone = page.time_zone;
  // The flow already says why the customer is back here.
  const { notice, around } = useFlowState();
  const today = localDate(new Date(), zone);
  const chosenDay = choices.start ? localDate(new Date(choices.start), zone) : null;
  const [firstDay] = useState(() => chosenDay ?? (around ? localDate(new Date(around), zone) : null));
  const [from, setFrom] = useState(() => rangeStart(today, firstDay));
  const [pickedDay, setPickedDay] = useState<string | null>(firstDay);

  const request = {
    serviceId: service.id,
    optionIds: choices.optionIds,
    staffId: choices.staffId || undefined,
    fromDate: from,
    days: RANGE_DAYS,
  };
  const query = useQuery({
    queryKey: ["availability", page.id, request],
    queryFn: () => bookingApi.availability(page.id, request),
    // Times go stale quickly: reload whenever the customer comes back.
    staleTime: 0,
    refetchOnWindowFocus: "always",
  });

  if (query.error instanceof ApiError && query.error.status === 404) {
    return <NotFoundPage />;
  }

  const current = query.data;
  const days = current?.days ?? [];
  const day = days.find((d) => d.local_date === pickedDay) ?? days.find((d) => d.slots.length > 0);
  const empty = current !== undefined && days.every((d) => d.slots.length === 0);
  const same = (start: string) => choices.start !== "" && Date.parse(start) === Date.parse(choices.start);
  const chosenIsShown = days.some((d) => d.local_date === chosenDay);
  const chosenIsFree = days.some((d) => d.slots.some((s) => same(s.start)));
  const taken = chosenIsShown && !chosenIsFree;
  const needsTime = page.booking_mode === "approval" || service.deposit.type !== "none";
  const staff = page.staff.filter((s) => service.eligible_staff_ids.includes(s.id));

  const move = (to: string) => {
    setFrom(to);
    setPickedDay(null);
  };

  return (
    <div className="stack">
      <SelectField
        label="Staff"
        value={choices.staffId}
        onChange={(e) => change({ staffId: e.target.value })}
      >
        <option value="">{messages.anyStaff}</option>
        {staff.map((s) => (
          <option key={s.id} value={s.id}>
            {s.display_name}
          </option>
        ))}
      </SelectField>
      {needsTime ? <p className="small muted">{messages.timeForConfirm}</p> : null}

      {query.isError ? (
        <Notice
          tone="danger"
          role="alert"
          action={
            <Button variant="secondary" loading={query.isFetching} onClick={() => void query.refetch()}>
              {messages.retry}
            </Button>
          }
        >
          {messages.timesFailed}
        </Notice>
      ) : null}
      {!current && !query.isError ? <Skeleton rows={3} /> : null}

      {current && !empty ? (
        <>
          <div className="day-strip" role="group" aria-label="Day">
            {days.map((d) => (
              <button
                key={d.local_date}
                type="button"
                className="day"
                aria-pressed={d === day}
                data-empty={d.slots.length === 0}
                onClick={() => setPickedDay(d.local_date)}
              >
                <span>{dayLabel(d.local_date)}</span>
                <span className="small">{d.slots.length === 0 ? messages.noTimes : `${d.slots.length} free`}</span>
              </button>
            ))}
          </div>
          {day ? (
            <section className="stack" aria-label={`Times on ${dayLabel(day.local_date)}`}>
              <h2>{formatDate(`${day.local_date}T12:00:00Z`, "UTC")}</h2>
              {day.slots.length === 0 ? (
                <p>{messages.noTimes}</p>
              ) : (
                <div className="slots">
                  {day.slots.map((s) => (
                    <button
                      key={s.start}
                      type="button"
                      className="slot tabular"
                      aria-pressed={same(s.start)}
                      onClick={() => change({ start: s.start })}
                    >
                      {formatTime(s.start, zone)}
                    </button>
                  ))}
                </div>
              )}
            </section>
          ) : null}
        </>
      ) : null}
      {empty ? <p>{messages.noTimesInRange}</p> : null}

      <div className="cluster">
        {from > today ? (
          <Button variant="secondary" onClick={() => move(addDays(from, -RANGE_DAYS))}>
            {messages.previousDays}
          </Button>
        ) : null}
        <Button variant="secondary" onClick={() => move(addDays(from, RANGE_DAYS))}>
          {messages.nextDays}
        </Button>
      </div>

      {taken && !notice ? (
        <Notice tone="warning" role="alert">
          {messages.timeJustTaken}
        </Notice>
      ) : null}
      <div className="flow-foot">
        <p aria-live="polite">{choices.start && !taken ? formatDateTime(choices.start, zone) : null}</p>
        <Button disabled={!choices.start || taken} onClick={() => next({ step: "review" })}>
          Continue
        </Button>
      </div>
    </div>
  );
}
