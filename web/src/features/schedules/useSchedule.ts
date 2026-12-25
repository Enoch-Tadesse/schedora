import { useQuery } from "@tanstack/react-query";

import { DEFAULT_ZONE } from "../../lib/format";
import { scheduleApi } from "../../lib/scheduleApi";
import { addDays, localDate } from "../booking/choices";

/** How far ahead planned hours and time off are listed: the longest range the API reads. */
const DAYS_AHEAD = 91;

/** A calendar's schedule from today; an empty staffId reads the opening hours. */
export function useSchedule(providerId: string, staffId: string) {
  const today = localDate(new Date(), DEFAULT_ZONE);
  return useQuery({
    queryKey: ["provider", providerId, "schedule", staffId, today],
    queryFn: () => scheduleApi.read(providerId, staffId, today, addDays(today, DAYS_AHEAD)),
    staleTime: 0,
  });
}
