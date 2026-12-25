import { Link } from "react-router-dom";

import { ButtonLink } from "../../components/Button";
import { ReliabilityBadge } from "../../components/ReliabilityBadge";
import { SmartImage } from "../../components/SmartImage";
import { categoryLabels } from "../../lib/categories";
import { formatDateTime, formatMoney } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import type { ProviderCard } from "../../lib/searchApi";
import { ratingText } from "../booking/bookingText";
import { flowPath } from "../booking/choices";

/** One business in the results (PUB-02). */
export function ResultCard({ card: c }: { card: ProviderCard }) {
  const page = `/p/${encodeURIComponent(c.slug)}`;
  const slot = c.earliest_slot;
  return (
    <li className="card result">
      {c.photo_url ? <SmartImage className="result__photo" src={c.photo_url} alt="" width={96} height={96} /> : null}
      <div className="result__main">
        <h2>
          <Link to={page}>{c.name}</Link>
        </h2>
        <p className="small muted">
          {categoryLabels[c.category] ?? c.category}, {fillMessage(messages.kmAway, { km: c.distance_km })}
        </p>
        <p className="small">{ratingText(c)}</p>
        <div className="cluster">
          <span>{fillMessage(messages.fromPrice, { price: formatMoney(c.price_from.amount_minor, c.price_from.currency) })}</span>
          <ReliabilityBadge band={c.reliability_band} />
        </div>
      </div>
      <div className="result__slot">
        {slot ? (
          <>
            <span className="small muted">{messages.earliestTime}</span>
            <ButtonLink
              variant="secondary"
              to={flowPath(c.slug, { step: "time", serviceId: slot.service_id, start: slot.start })}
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
