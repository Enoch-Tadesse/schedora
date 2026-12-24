import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";

import { EmptyState } from "../../components/EmptyState";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import type { ProviderPage, ServiceSummary } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { flowPath, parseChoices, reachableStep, type Choices, type Step } from "./choices";
import { useProviderPage } from "./queries";
import { ReviewStep } from "./ReviewStep";
import { ServiceStep } from "./ServiceStep";
import { TimeStep } from "./TimeStep";
import { useFlowEnd, useFlowState, type FlowState } from "./useFinishFlow";

const steps: Array<{ id: Step; title: string }> = [
  { id: "service", title: "Choose a service" },
  { id: "time", title: "Choose a time" },
  { id: "review", title: "Review and confirm" },
];

export interface StepProps {
  page: ProviderPage;
  choices: Choices;
  service: ServiceSummary | undefined;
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
  const service = page.services.find((s) => s.id === asked.serviceId);
  // An old link may name options or staff the service no longer has.
  const choices: Choices = {
    ...asked,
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

  const gone = choices.serviceId !== "" && !service ? messages.serviceGone : null;
  const message = notice ?? gone;
  const props: StepProps = { page, choices: { ...choices, step }, service, change, next, sendBack };
  return (
    <section className="page">
      <header className="page__header">
        <p className="small muted">
          Step {position + 1} of {steps.length}
        </p>
        <h1 ref={heading} tabIndex={-1}>
          {steps[position]?.title}
        </h1>
        <p>
          <Link to={`/p/${page.slug}`}>{page.name}</Link>
        </p>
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
}

/** BKG-01 to BKG-03: one form over three steps, with every choice in the address. */
export default function BookingFlowPage() {
  const { slug = "" } = useParams();
  const query = useProviderPage(slug);
  useFlowEnd();
  return <QueryView query={query}>{(page) => <Flow page={page} />}</QueryView>;
}
