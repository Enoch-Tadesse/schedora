import { Button } from "../../components/Button";
import { Notice } from "../../components/Notice";
import { Skeleton } from "../../components/Skeleton";
import { formatDate, formatTime } from "../../lib/format";
import { messages } from "../../lib/messages";
import type { Slot, useSlots } from "./useSlots";

/** Noon UTC falls on the same calendar day in every zone the product serves. */
function dayLabel(date: string): string {
  return formatDate(`${date}T12:00:00Z`, "UTC", "short");
}

/** Keeps the open day visible in the strip, which scrolls sideways. */
const showDay = (el: HTMLButtonElement | null) => el?.scrollIntoView?.({ block: "nearest", inline: "center" });

export function SlotPicker({ slots, onPick }: { slots: ReturnType<typeof useSlots>; onPick: (slot: Slot) => void }) {
  const { query, days, day } = slots;
  const empty = query.data !== undefined && days.every((d) => d.slots.length === 0);
  return (
    <>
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
      {!query.data && !query.isError ? <Skeleton rows={3} /> : null}

      {query.data && !empty ? (
        <>
          <div className="day-strip" role="group" aria-label="Day">
            {days.map((d) => (
              <button
                key={d.local_date}
                ref={d === day ? showDay : undefined}
                type="button"
                className="day"
                aria-pressed={d === day}
                data-empty={d.slots.length === 0}
                onClick={() => slots.setDay(d.local_date)}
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
                      aria-pressed={slots.same(s.start)}
                      onClick={() => onPick(s)}
                    >
                      {formatTime(s.start, slots.zone)}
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
        {slots.previous ? (
          <Button variant="secondary" onClick={slots.previous}>
            {messages.previousDays}
          </Button>
        ) : null}
        <Button variant="secondary" onClick={slots.next}>
          {messages.nextDays}
        </Button>
      </div>
    </>
  );
}
