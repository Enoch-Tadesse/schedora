import { Link } from "react-router-dom";

import { ButtonLink } from "../../components/Button";
import { Icon } from "../../components/Icon";
import { ReliabilityBadge } from "../../components/ReliabilityBadge";
import { SmartImage } from "../../components/SmartImage";
import { categoryLabels } from "../../lib/categories";
import { formatDateTime, formatMoney } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import type { ProviderCard } from "../../lib/searchApi";
import { ratingText } from "../booking/bookingText";
import { flowPath } from "../booking/choices";

export interface ResultCardProps {
  card: ProviderCard;
  /** The card under the pointer or with focus, for the map. */
  onPoint?: (id: string | null) => void;
}

/** One business in the results (PUB-02). */
export function ResultCard({ card: c, onPoint }: ResultCardProps) {
  const page = `/p/${encodeURIComponent(c.slug)}`;
  const slot = c.earliest_slot;
  return (
    <li
      className="result"
      // Not onMouseEnter: React misses it when the card appears under a pointer that is already there.
      onMouseOver={() => onPoint?.(c.id)}
      onMouseLeave={() => onPoint?.(null)}
      onFocus={() => onPoint?.(c.id)}
      onBlur={() => onPoint?.(null)}
    >
      {c.photo_url ? <SmartImage className="result__photo" src={c.photo_url} alt="" width={224} height={168} /> : null}
      <div className="result__main">
        <h2>
          <Link to={page}>{c.name}</Link>
        </h2>
        <p className="small muted">
          {categoryLabels[c.category] ?? c.category}, {fillMessage(messages.kmAway, { km: c.distance_km })}
        </p>
        <p className="flex items-center gap-1.5 text-sm">
          {c.review_count > 0 ? <Icon name="star" className="size-4 fill-current text-primary" /> : null}
          <span>{ratingText(c)}</span>
        </p>
        <div className="cluster">
          <span className="font-semibold">{fillMessage(messages.fromPrice, { price: formatMoney(c.price_from.amount_minor, c.price_from.currency) })}</span>
          <ReliabilityBadge band={c.reliability_band} />
        </div>
      </div>
      <div className="result__slot">
        {slot ? (
          <>
            <span className="small muted">{messages.earliestTime}</span>
            <ButtonLink
              variant="secondary"
              to={flowPath(c.slug, { step: "time", serviceIds: [slot.service_id], start: slot.start })}
              aria-label={fillMessage(messages.bookAt, { name: c.name, time: formatDateTime(slot.start, c.time_zone) })}
            >
              {formatDateTime(slot.start, c.time_zone)}
            </ButtonLink>
          </>
        ) : (
          <ButtonLink variant="secondary" to={page} aria-label={`${messages.checkAvailability}, ${c.name}`}>
            {messages.checkAvailability}
          </ButtonLink>
        )}
      </div>
    </li>
  );
}
