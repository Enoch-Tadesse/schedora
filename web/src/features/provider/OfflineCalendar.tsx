import { useEffect, useState } from "react";

import { EmptyState } from "../../components/EmptyState";
import { Skeleton } from "../../components/Skeleton";
import { formatDateTime } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { readCalendar, type SavedCalendar } from "../../lib/offlineCalendar";
import { calendarHeading } from "./calendar";
import { Board } from "./CalendarBoard";

const READ_ONLY = {};

/** PRV-04 without a connection: the last loaded calendar, to look at only (US-048). */
export function OfflineCalendar() {
  const [saved, setSaved] = useState<SavedCalendar | null>();
  useEffect(() => {
    let current = true;
    void readCalendar(Date.now()).then((found) => {
      if (current) {
        setSaved(found);
      }
    });
    return () => {
      current = false;
    };
  }, []);

  if (saved === undefined) {
    return <Skeleton />;
  }
  if (!saved) {
    return (
      <section className="page">
        <h1>{messages.calendar}</h1>
        <EmptyState title={messages.noOfflineCalendar} />
      </section>
    );
  }
  const { calendar, mode, dates, providerName, savedAt } = saved;
  return (
    <section className="page">
      <header className="page__header">
        <h1>{messages.calendar}</h1>
        <p>{calendarHeading(mode, dates)}</p>
        <p className="small muted">{fillMessage(messages.calendarAsOf, { business: providerName, time: formatDateTime(new Date(savedAt).toISOString(), calendar.time_zone) })}</p>
      </header>
      <Board cal={calendar} mode={mode} dates={dates} on={READ_ONLY} />
    </section>
  );
}
