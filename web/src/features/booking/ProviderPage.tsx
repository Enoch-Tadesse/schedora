import { lazy, Suspense, type ComponentType } from "react";
import { Outlet, useParams } from "react-router-dom";

import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { useLowBandwidth } from "../../app/contexts";
import { ButtonAnchor, ButtonLink } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { Icon } from "../../components/Icon";
import { Notice } from "../../components/Notice";
import type { PlaceMapProps } from "../../components/PlaceMap";
import { QueryView } from "../../components/QueryView";
import { ReliabilityBadge } from "../../components/ReliabilityBadge";
import { SmartImage } from "../../components/SmartImage";
import type { ProviderPage as Page, ServiceSummary } from "../../lib/bookingApi";
import { categoryLabels } from "../../lib/categories";
import { formatMoney } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { areaText, depositText, directionsHref, ratingText } from "./bookingText";
import { flowPath } from "./choices";
import { useProviderPage } from "./queries";

// A map that cannot load is no reason to lose the page: the directions stay.
const loadMap = (): Promise<{ default: ComponentType<PlaceMapProps> }> =>
  import("../../components/PlaceMap").catch(() => ({ default: () => null }));
const PlaceMap = lazy(loadMap);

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
          to={flowPath(slug, { step: service.options.length > 0 ? "service" : "time", serviceIds: [service.id] })}
          aria-label={`Book ${service.name}`}
        >
          Book
        </ButtonLink>
      ) : null}
    </li>
  );
}

function Details({ page }: { page: Page }) {
  const { enabled: lowBandwidth } = useLowBandwidth();
  const takesDeposit = page.services.some((s) => s.deposit.type !== "none");
  return (
    <article className="page lg:gap-8">
      {page.photo_url ? (
        <SmartImage
          className="aspect-video max-h-[25rem] w-full rounded-2xl bg-muted object-cover"
          src={page.photo_url}
          alt={fillMessage(messages.photoOf, { name: page.name })}
        />
      ) : null}
      <div className="split">
        <div className="page lg:gap-8">
          <header className="grid gap-3">
            <h1 className="lg:text-5xl lg:leading-13">{page.name}</h1>
            <p className="muted">
              {categoryLabels[page.category] ?? page.category}, {areaText(page.sub_city, page.woreda)}
            </p>
            <div className="cluster">
              <span className="flex items-center gap-1.5 font-semibold">
                {page.review_count > 0 ? <Icon name="star" className="fill-current text-primary" /> : null}
                <span>{ratingText(page)}</span>
              </span>
              <ReliabilityBadge band={page.reliability_band} />
            </div>
            {page.description ? <p className="max-w-[65ch] text-lg leading-7">{page.description}</p> : null}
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

          {page.staff.length > 0 ? (
            <section className="stack" aria-labelledby="staff-title">
              <h2 id="staff-title">Staff</h2>
              <ul className="flex flex-wrap gap-x-6 gap-y-3">
                {page.staff.map((s) => (
                  <li key={s.id} className="flex items-center gap-3">
                    <Avatar className="size-11">
                      <AvatarFallback aria-hidden="true">{s.display_name.slice(0, 1)}</AvatarFallback>
                    </Avatar>
                    {s.display_name}
                  </li>
                ))}
              </ul>
            </section>
          ) : null}

          {takesDeposit && page.payment_instructions ? (
            <section className="stack stack--tight" aria-labelledby="payment-title">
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
        </div>

        <section className="split__side card stack" aria-labelledby="place-title">
          <h2 id="place-title">Finding the business</h2>
          {lowBandwidth ? null : (
            <Suspense fallback={<div className="map" />}>
              <PlaceMap lat={page.location.lat} lng={page.location.lng} label={fillMessage(messages.mapOf, { name: page.name })} />
            </Suspense>
          )}
          <p>{page.landmark}</p>
          <div className="grid gap-2">
            <ButtonAnchor href={directionsHref(page.location.lat, page.location.lng)}>
              <Icon name="route" />
              Directions
            </ButtonAnchor>
            <ButtonAnchor href={`tel:${page.business_phone_e164}`}>
              <Icon name="phone" />
              Call {page.business_phone_e164}
            </ButtonAnchor>
          </div>
        </section>
      </div>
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
