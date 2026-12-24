import { Outlet, useParams } from "react-router-dom";

import { ButtonLink } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import type { ProviderPage as Page, ServiceSummary } from "../../lib/bookingApi";
import { formatMoney } from "../../lib/format";
import { messages } from "../../lib/messages";
import { areaText, depositText, directionsHref } from "./bookingText";
import { flowPath } from "./choices";
import { useProviderPage } from "./queries";

function ServiceItem({ service, slug, bookable }: { service: ServiceSummary; slug: string; bookable: boolean }) {
  const facts = [
    `${service.duration_minutes} min`,
    formatMoney(service.price.amount_minor, service.price.currency),
    depositText(service),
  ].filter(Boolean);
  return (
    <li className="list__row">
      <div className="list__main">
        <strong>{service.name}</strong>
        <span className="small muted tabular">{facts.join(", ")}</span>
        {service.description ? <span className="small">{service.description}</span> : null}
        {service.options.length > 0 ? (
          <span className="small muted">Options: {service.options.map((o) => o.name).join(", ")}</span>
        ) : null}
      </div>
      {bookable ? (
        <ButtonLink
          to={flowPath(slug, { step: service.options.length > 0 ? "service" : "time", serviceId: service.id })}
          aria-label={`Book ${service.name}`}
        >
          Book
        </ButtonLink>
      ) : null}
    </li>
  );
}

function ratingText(page: Page): string {
  if (page.rating_average === null || page.review_count === 0) {
    return messages.noReviews;
  }
  const count = page.review_count === 1 ? "1 review" : `${page.review_count} reviews`;
  return `${page.rating_average.toFixed(1)} out of 5 from ${count}`;
}

function Details({ page }: { page: Page }) {
  const takesDeposit = page.services.some((s) => s.deposit.type !== "none");
  return (
    <article className="page">
      <header className="page__header">
        <h1>{page.name}</h1>
        <p className="muted">
          <span className="capitalize">{page.category}</span>, {areaText(page.sub_city, page.woreda)}
        </p>
        {page.description ? <p>{page.description}</p> : null}
        <p className="small muted">{page.booking_mode === "instant" ? messages.bookedInstantly : messages.confirmsRequests}</p>
      </header>

      {page.accepting_bookings ? null : <Notice tone="warning">{messages.notTakingBookings}</Notice>}

      <section className="stack" aria-labelledby="services-title">
        <h2 id="services-title">Services</h2>
        {page.services.length === 0 ? (
          <EmptyState title={messages.noServices} />
        ) : (
          <ul className="list card">
            {page.services.map((s) => (
              <ServiceItem key={s.id} service={s} slug={page.slug} bookable={page.accepting_bookings} />
            ))}
          </ul>
        )}
      </section>

      <section className="stack" aria-labelledby="place-title">
        <h2 id="place-title">Finding the business</h2>
        <p>{page.landmark}</p>
        <div className="cluster">
          <a className="button button--secondary" href={directionsHref(page.location.lat, page.location.lng)}>
            Directions
          </a>
          <a className="button button--secondary" href={`tel:${page.business_phone_e164}`}>
            Call {page.business_phone_e164}
          </a>
        </div>
      </section>

      {page.staff.length > 0 ? (
        <section className="stack" aria-labelledby="staff-title">
          <h2 id="staff-title">Staff</h2>
          <p>{page.staff.map((s) => s.display_name).join(", ")}</p>
        </section>
      ) : null}

      {takesDeposit && page.payment_instructions ? (
        <section className="stack" aria-labelledby="payment-title">
          <h2 id="payment-title">Paying a deposit</h2>
          <p className="prewrap">{page.payment_instructions}</p>
        </section>
      ) : null}

      <section className="stack" aria-labelledby="reviews-title">
        <h2 id="reviews-title">Reviews</h2>
        <p>{ratingText(page)}</p>
        <div>
          <ButtonLink variant="secondary" to={`/p/${encodeURIComponent(page.slug)}/reviews`}>
            {messages.allReviews}
          </ButtonLink>
        </div>
      </section>
    </article>
  );
}

/** PUB-05 Provider page, also the address of a business's booking link. */
export default function ProviderPage() {
  const { slug = "" } = useParams();
  const query = useProviderPage(slug);
  return (
    <>
      <QueryView query={query}>{(page) => <Details page={page} />}</QueryView>
      <Outlet />
    </>
  );
}
