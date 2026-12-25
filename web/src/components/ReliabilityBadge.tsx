import { messages } from "../lib/messages";
import { Icon } from "./Icon";

/** Shown only when earned (TSP §5.11). */
export function ReliabilityBadge({ band }: { band: string | null }) {
  if (!band) {
    return null;
  }
  return (
    <span className={band === "reliable" ? "chip chip--success" : "chip"}>
      <Icon name="shield" />
      {band === "reliable" ? messages.reliable : messages.usuallyReliable}
    </span>
  );
}
