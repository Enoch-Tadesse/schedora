import { useEffect, useState } from "react";

import { EmptyState } from "../../components/EmptyState";
import { Skeleton } from "../../components/Skeleton";
import { formatDateTime } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { readCalendar, type SavedCalendar } from "../../lib/offlineCalendar";
import { calendarHeading } from "./calendar";
import { Board } from "./CalendarBoard";

const READ_ONLY = {};

/** The last calendar saved on this device, to look at only (US-048). */
export function SavedCalendarView({ providerId }: { providerId?: string }) {
  const [saved, setSaved] = useState<SavedCalendar | null>();
  useEffect(() => {
    let current = true;
    void readCalendar(Date.now(), providerId).then((found) => {
      if (current) {
        setSaved(found);
      }
    });
    return () => {
      current = false;
    };
  }, [providerId]);

  if (saved === undefined) {
    return <Skeleton />;
  }
  if (!saved) {
    return <EmptyState title={messages.noOfflineCalendar} />;
  }
  const { calendar, mode, dates, providerName, savedAt } = saved;
  return (
    <>
      <p>{calendarHeading(mode, dates)}</p>
      <p className="small muted">{fillMessage(messages.calendarAsOf, { business: providerName, time: formatDateTime(new Date(savedAt).toISOString(), calendar.time_zone) })}</p>
      <Board cal={calendar} mode={mode} dates={dates} on={READ_ONLY} />
    </>
  );
}

/** PRV-04 opened without a connection, when not even the account can be loaded. */
export function OfflineCalendar() {
  return (
    <section className="page">
      <h1>{messages.calendar}</h1>
      <SavedCalendarView />
    </section>
  );
}
