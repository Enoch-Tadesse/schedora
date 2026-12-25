import { Button } from "../../components/Button";
import type { Booking } from "../../lib/bookingApi";
import { downloadCalendarFile, googleCalendarHref } from "../../lib/calendarFile";
import { messages } from "../../lib/messages";

/** A file for the phone's calendar, or a prepared Google Calendar entry (BKG-04, CUS-02). */
export function AddToCalendar({ booking }: { booking: Booking }) {
  return (
    <>
      <Button variant="secondary" onClick={() => downloadCalendarFile(booking)}>
        {messages.addToCalendar}
      </Button>
      <a className="button button--secondary" href={googleCalendarHref(booking)} target="_blank" rel="noreferrer">
        {messages.googleCalendar}
      </a>
    </>
  );
}
