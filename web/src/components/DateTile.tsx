import { cn } from "cn";

/** The day of an appointment at a glance. The full date is always written beside it. */
export function DateTile({ at, zone, className }: { at: string; zone?: string; className?: string }) {
  const part = (options: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat("en-GB", { timeZone: zone, ...options }).format(new Date(at));
  return (
    <span aria-hidden="true" className={cn("grid w-14 shrink-0 overflow-hidden rounded-lg border bg-card text-center", className)}>
      <span className="bg-pitaya py-0.5 text-xs font-semibold text-white">{part({ month: "short" })}</span>
      <span className="pt-1 text-2xl leading-7 font-bold tabular-nums">{part({ day: "numeric" })}</span>
      <span className="pb-1 text-xs text-muted-foreground">{part({ weekday: "short" })}</span>
    </span>
  );
}
