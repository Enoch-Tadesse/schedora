import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearchParams } from "react-router-dom";

import { useConnectivity } from "../../app/contexts";
import { Button } from "../../components/Button";
import { Field, SelectField } from "../../components/Field";
import { Icon } from "../../components/Icon";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import type { Membership } from "../../lib/api";
import { deskApi } from "../../lib/bookingApi";
import { DEFAULT_ZONE } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { saveCalendar } from "../../lib/offlineCalendar";
import { useMe } from "../auth/useAuth";
import { addDays, localDate } from "../booking/choices";
import type { SchedulesState } from "../schedules/draft";
import { BookingPanel } from "./BookingPanel";
import { BusinessGate } from "./BusinessGate";
import { useStaff } from "./business";
import { calendarDates, calendarHeading, isDate, type CalendarMode } from "./calendar";
import { Board } from "./CalendarBoard";
import { NewBookingDrawer, type Prefill } from "./NewBookingDrawer";
import { SavedCalendarView } from "./OfflineCalendar";

/** How often an open calendar looks for changes made elsewhere. */
const REFRESH_MS = 60_000;

/** "Next day" shown as "Next": the view next to it says the rest. */
function Short({ text }: { text: string }) {
  const cut = text.indexOf(" ");
  return (
    <>
      {text.slice(0, cut)}
      <span className="visually-hidden">{text.slice(cut)}</span>
    </>
  );
}

const REQUESTS_COUNTED = 20;

function RequestsLink({ providerId }: { providerId: string }) {
  const query = useQuery({
    queryKey: ["provider", providerId, "requests", "count"],
    queryFn: () => deskApi.requests(providerId, REQUESTS_COUNTED),
    refetchInterval: REFRESH_MS,
  });
  const count = query.data?.items.length ?? 0;
  if (count === 0) {
    return null;
  }
  const shown = query.data?.next_cursor ? `${count}+` : String(count);
  return (
    <p className="flex min-h-11 items-center lg:ml-auto">
      <Link className="font-semibold" to="/business/requests">
        {count === 1 ? messages.oneRequestWaiting : fillMessage(messages.requestsWaiting, { count: shown })}
      </Link>
    </p>
  );
}

function CalendarScreen({ business }: { business: Membership }) {
  const providerId = business.provider.id;
  const desk = business.role !== "staff";
  const { online, writesDisabled } = useConnectivity();
  const [params, setParams] = useSearchParams();
  const [drawer, setDrawer] = useState<Prefill | null>(null);
  const navigate = useNavigate();

  const today = localDate(new Date(), DEFAULT_ZONE);
  const asked = params.get("date");
  const date = isDate(asked) ? asked : today;
  const mode: CalendarMode = params.get("view") === "week" ? "week" : "day";
  const staffId = desk ? (params.get("staff") ?? "") : "";
  const bookingId = params.get("booking");
  const dates = calendarDates(date, mode);
  const from = dates[0] ?? date;
  const to = dates[dates.length - 1] ?? date;

  const update = (changes: Record<string, string | null>, replace = true) =>
    setParams(
      (current) => {
        const next = new URLSearchParams(current);
        for (const [name, value] of Object.entries(changes)) {
          if (value) {
            next.set(name, value);
          } else {
            next.delete(name);
          }
        }
        return next;
      },
      { replace },
    );

  const staff = useStaff(providerId, desk);
  const query = useQuery({
    queryKey: ["provider", providerId, "calendar", from, to, staffId],
    queryFn: () => deskApi.calendar(providerId, { from, to, staffId }),
    staleTime: 0,
    refetchOnWindowFocus: "always",
    refetchInterval: REFRESH_MS,
  });
  const userId = useMe().data?.id;
  const loaded = query.data;
  const [providerName, savedDates] = [business.provider.name, dates.join()];
  useEffect(() => {
    // Only the whole business: the saved copy does not say whom it leaves out.
    if (loaded && userId && !staffId) {
      void saveCalendar({ providerId, providerName, userId, mode, dates: savedDates.split(","), calendar: loaded, savedAt: Date.parse(loaded.generated_at) });
    }
  }, [loaded, userId, providerId, providerName, mode, savedDates, staffId]);
  const book = desk && !writesDisabled && (staff.data?.length ?? 0) > 0 ? setDrawer : undefined;
  const markAbsent = (id: string) => {
    const state: SchedulesState = { editor: { kind: "time-off", staffId: id, absent: true } };
    navigate(`/business/schedules?staff=${encodeURIComponent(id)}`, { state });
  };
  const step = mode === "week" ? 7 : 1;
  const heading = calendarHeading(mode, dates);

  return (
    <section className="page">
      <div className="page__top">
        <header>
          <h1>{messages.calendar}</h1>
          <p className="text-lg text-muted-foreground">{heading}</p>
        </header>
        {book ? (
          <div className="cluster">
            <Button variant="secondary" onClick={() => markAbsent(staffId || (staff.data?.[0]?.id ?? ""))}>
              {messages.markAbsent}
            </Button>
            <Button onClick={() => book({ date, time: "", staffId })}>
              <Icon name="plus" />
              {messages.newBooking}
            </Button>
          </div>
        ) : null}
      </div>
      <div className="cal-tools">
        <div className="segmented" role="group" aria-label="View">
          {(["day", "week"] as const).map((m) => (
            <button
              key={m}
              type="button"
              className="segmented__option"
              aria-pressed={mode === m}
              onClick={() => update({ view: m === "week" ? "week" : null })}
            >
              {m === "week" ? "Week" : "Day"}
            </button>
          ))}
        </div>
        <div className="flex gap-2">
          <Button variant="secondary" className="px-3.5" onClick={() => update({ date: addDays(date, -step) })}>
            <Icon name="previous" />
            <Short text={mode === "week" ? messages.previousWeek : messages.previousDay} />
          </Button>
          <Button variant="secondary" className="px-3.5" onClick={() => update({ date: null })}>
            {messages.today}
          </Button>
          <Button variant="secondary" className="px-3.5" onClick={() => update({ date: addDays(date, step) })}>
            <Short text={mode === "week" ? messages.nextWeek : messages.nextDay} />
            <Icon name="next" />
          </Button>
        </div>
        <Field className="cal-tool" label="Date" type="date" value={date} onChange={(e) => isDate(e.target.value) && update({ date: e.target.value })} />
        {(staff.data?.length ?? 0) > 1 ? (
          <SelectField className="cal-tool" label="Staff" value={staffId} onChange={(e) => update({ staff: e.target.value || null })}>
            <option value="">{messages.allStaff}</option>
            {staff.data?.map((s) => (
              <option key={s.id} value={s.id}>
                {s.display_name}
              </option>
            ))}
          </SelectField>
        ) : null}
        {desk ? <RequestsLink providerId={providerId} /> : null}
      </div>
      {!online && !loaded ? (
        <>
          <Notice tone="info">{messages.dayNotLoaded}</Notice>
          <SavedCalendarView providerId={providerId} />
        </>
      ) : (
        <QueryView query={query}>
          {(cal) => <Board cal={cal} mode={mode} dates={dates} on={{ open: online ? (id) => update({ booking: id }, false) : undefined, book }} />}
        </QueryView>
      )}
      {bookingId ? (
        <BookingPanel key={bookingId} providerId={providerId} bookingId={bookingId} desk={desk} onClose={() => update({ booking: null })} />
      ) : null}
      {drawer ? (
        <NewBookingDrawer
          providerId={providerId}
          zone={query.data?.time_zone ?? DEFAULT_ZONE}
          staff={staff.data ?? []}
          prefill={drawer}
          onSaved={(id, day) => {
            setDrawer(null);
            update({ booking: id, date: day }, false);
          }}
          onClose={() => setDrawer(null)}
        />
      ) : null}
    </section>
  );
}

/** PRV-04 Calendar, for every role; the API limits the staff role to its own. */
export default function CalendarPage() {
  return <BusinessGate>{(b) => <CalendarScreen key={b.provider.id} business={b} />}</BusinessGate>;
}
