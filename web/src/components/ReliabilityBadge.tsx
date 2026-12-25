import { Badge } from "@/components/ui/badge";
import { messages } from "../lib/messages";
import { Icon } from "./Icon";

/** Shown only when earned (TSP §5.11). */
export function ReliabilityBadge({ band }: { band: string | null }) {
  if (!band) {
    return null;
  }
  return (
    <Badge variant={band === "reliable" ? "success" : "neutral"}>
      <Icon name="shield" />
      {band === "reliable" ? messages.reliable : messages.usuallyReliable}
    </Badge>
  );
}
