import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { cn } from "cn";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";

import { EmptyState } from "../../components/EmptyState";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import { SmartImage } from "../../components/SmartImage";
import { DESKTOP, useMediaQuery } from "../../hooks/useMediaQuery";
import type { ProviderPage } from "../../lib/bookingApi";
import { formatDateTime, formatMoney } from "../../lib/format";
import { messages } from "../../lib/messages";
import { flowPath, parseChoices, reachableStep, totals, visitOf, type Choices, type Step, type Visit } from "./choices";
import { useProviderPage } from "./queries";
import { ReviewStep } from "./ReviewStep";
import { ServiceStep } from "./ServiceStep";
import { TimeStep } from "./TimeStep";
import { useFlowEnd, useFlowState, type FlowState } from "./useFinishFlow";

const steps: Array<{ id: Step; title: string }> = [
  { id: "service", title: "Choose services" },
  { id: "time", title: "Choose a time" },
  { id: "review", title: "Review and confirm" },
];

export interface StepProps {
  page: ProviderPage;
  choices: Choices;
  /** The chosen services as one. */
  service: Visit | undefined;
  /** Records a choice in the current address. */
  change: (next: Partial<Choices>) => void;
  /** Opens a later step as a new history entry. */
  next: (next: Partial<Choices>) => void;
  /** Returns to an earlier step with the reason (UFS J-C04). */
  sendBack: (step: Step, notice: string) => void;
}

function Flow({ page }: { page: ProviderPage }) {
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const { depth = 0, notice } = useFlowState();
  const heading = useRef<HTMLHeadingElement>(null);
  const wide = useMediaQuery(DESKTOP);

  const address = params.toString();
  // The address follows a choice a moment later (router updates are
  // transitions), so the newest choices are kept here until it catches up.
  const [draft, setDraft] = useState<{ from: string; choices: Choices } | null>(null);
  if (draft && draft.from !== address) {
    setDraft(null);
  }
  const asked = useMemo(
    () => (draft?.from === address ? draft.choices : parseChoices(new URLSearchParams(address))),
    [address, draft],
  );
  const service = visitOf(page, asked.serviceIds);
  // An old link may name options or staff the service no longer has.
  const choices: Choices = {
    ...asked,
    serviceIds: service?.parts.map((s) => s.id) ?? [],
    optionIds: asked.optionIds.filter((id) => service?.options.some((o) => o.id === id)),
    staffId: service?.eligible_staff_ids.includes(asked.staffId) ? asked.staffId : "",
  };
  const step = reachableStep(choices, service);
  const position = steps.findIndex((s) => s.id === step);

  const go = useCallback(
    (next: Partial<Choices>, state: FlowState, replace: boolean) => {
      navigate(flowPath(page.slug, { ...asked, ...next }), { state, replace });
    },
    [asked, navigate, page.slug],
  );
  const change = useCallback(
    (next: Partial<Choices>) => {
      setDraft({ from: address, choices: { ...asked, ...next } });
      go(next, { depth }, true);
    },
    [address, asked, depth, go],
  );
  const next = useCallback((n: Partial<Choices>) => go(n, { depth: depth + 1 }, false), [depth, go]);
  // The rejected time is dropped: a list from the cache may still show it.
  const { start } = choices;
  const sendBack = useCallback(
    (s: Step, why: string) => go({ step: s, start: "" }, { depth, notice: why, around: start }, true),
    [depth, go, start],
  );

  // Steps share one address path, so the shell does not move focus for them.
  useEffect(() => {
    heading.current?.focus({ preventScroll: true });
    window.scrollTo({ top: 0 });
  }, [step]);

  if (!page.accepting_bookings) {
    return (
      <EmptyState title={messages.notTakingBookings} action={<Link to={`/p/${page.slug}`}>{messages.backToBusiness}</Link>} />
    );
  }

  const gone = asked.serviceIds.some((id) => !page.services.some((s) => s.id === id)) ? messages.serviceGone : null;
  const message = notice ?? gone;
  const props: StepProps = { page, choices: { ...choices, step }, service, change, next, sendBack };
  const main = (
    <section className="page">
      <header className="page__header">
        <div className="flex items-center gap-4">
          <p className="small muted">
            Step {position + 1} of {steps.length}
          </p>
          <span aria-hidden="true" className="flex max-w-60 flex-1 gap-1.5">
            {steps.map((s, i) => (
              <span key={s.id} className={cn("h-1.5 flex-1 rounded-full transition-colors duration-200", i <= position ? "bg-pitaya" : "bg-border")} />
            ))}
          </span>
        </div>
        <h1 ref={heading} tabIndex={-1}>
          {steps[position]?.title}
        </h1>
        {wide ? null : (
          <p>
            <Link to={`/p/${page.slug}`}>{page.name}</Link>
          </p>
        )}
      </header>
      {message ? (
        <Notice tone="warning" role="alert">
          {message}
        </Notice>
      ) : null}
      {step === "service" || !service ? (
        <ServiceStep {...props} />
      ) : step === "time" ? (
        <TimeStep {...props} service={service} />
      ) : (
        <ReviewStep {...props} service={service} />
      )}
    </section>
  );
  return wide ? (
    <div className="split">
      {main}
      <Summary page={page} choices={choices} service={step === "review" ? undefined : service} />
    </div>
  ) : (
    main
  );
}

/** What is chosen so far, beside the steps on a wide screen. The review step lists it all itself. */
function Summary({ page, choices, service }: { page: ProviderPage; choices: Choices; service: Visit | undefined }) {
  const sum = service ? totals(service, choices.optionIds) : null;
  return (
    <aside className="split__side overflow-hidden rounded-xl border bg-card" aria-label={messages.yourBooking}>
      {page.photo_url ? <SmartImage src={page.photo_url} alt="" className="aspect-16/9 w-full object-cover" /> : null}
      <div className="grid gap-5 p-5">
        <div>
          <Link className="text-lg font-semibold text-foreground" to={`/p/${page.slug}`}>
            {page.name}
          </Link>
          <p className="small muted">{page.landmark}</p>
        </div>
        {service && sum ? (
          <dl className="grid gap-3 border-t pt-5">
            <div>
              <dt className="small muted">{service.parts.length > 1 ? "Services" : "Service"}</dt>
              <dd className="font-semibold">
                {[service.name, ...service.options.filter((o) => choices.optionIds.includes(o.id)).map((o) => o.name)].join(", ")}
              </dd>
            </div>
            {choices.start ? (
              <div>
                <dt className="small muted">Time</dt>
                <dd className="font-semibold">{formatDateTime(choices.start, page.time_zone)}</dd>
              </div>
            ) : null}
            <div className="flex items-baseline justify-between border-t pt-4">
              <dt>Total, {sum.minutes} min</dt>
              <dd className="text-xl font-bold tabular-nums">{formatMoney(sum.amountMinor, service.price.currency)}</dd>
            </div>
          </dl>
        ) : null}
      </div>
    </aside>
  );
}

/** BKG-01 to BKG-03: one form over three steps, with every choice in the address. */
export default function BookingFlowPage() {
  const { slug = "" } = useParams();
  const query = useProviderPage(slug);
  useFlowEnd();
  return <QueryView query={query}>{(page) => <Flow page={page} />}</QueryView>;
}
