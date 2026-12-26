import { useState } from "react";
import { useQuery } from "@tanstack/react-query";

import type { Availability } from "../../lib/bookingApi";
import { addDays, localDate, RANGE_DAYS, rangeStart } from "./choices";

export type Slot = Availability["days"][number]["slots"][number];

export interface SlotSource {
  /** Must start with "availability", which every booking change invalidates. */
  queryKey: readonly ["availability", ...unknown[]];
  load: (fromDate: string) => Promise<Availability>;
  zone: string;
  /** The chosen instant, or empty. */
  start: string;
  /** An instant whose day opens first when nothing is chosen. */
  around?: string;
}

/** The free times of two weeks at a time, and whether the chosen one is still among them. */
export function useSlots({ queryKey, load, zone, start, around }: SlotSource) {
  const today = localDate(new Date(), zone);
  const chosenDay = start ? localDate(new Date(start), zone) : null;
  const [firstDay] = useState(() => chosenDay ?? (around ? localDate(new Date(around), zone) : null));
  const [from, setFrom] = useState(() => rangeStart(today, firstDay));
  const [pickedDay, setPickedDay] = useState<string | null>(firstDay);
  const query = useQuery({
    queryKey: [...queryKey, from],
    queryFn: () => load(from),
    // Times go stale quickly: reload whenever the customer comes back.
    staleTime: 0,
    refetchOnWindowFocus: "always",
  });
  const days = query.data?.days ?? [];
  const same = (at: string) => start !== "" && Date.parse(at) === Date.parse(start);
  const move = (days: number) => {
    setFrom(addDays(from, days));
    setPickedDay(null);
  };
  return {
    query,
    days,
    day: days.find((d) => d.local_date === pickedDay) ?? days.find((d) => d.slots.length > 0),
    setDay: setPickedDay,
    same,
    taken: days.some((d) => d.local_date === chosenDay) && !days.some((d) => d.slots.some((s) => same(s.start))),
    previous: from > today ? () => move(-RANGE_DAYS) : null,
    next: () => move(RANGE_DAYS),
    zone,
  };
}
