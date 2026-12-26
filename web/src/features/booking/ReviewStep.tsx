import { Fragment, useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, Navigate, useLocation, useNavigate } from "react-router-dom";

import { useConnectivity } from "../../app/contexts";
import { Button } from "../../components/Button";
import { Modal } from "../../components/Modal";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import { Skeleton } from "../../components/Skeleton";
import { useRetryCountdown } from "../../hooks/useRetryCountdown";
import type { User } from "../../lib/api";
import { bookingApi, type Attendee, type Quote } from "../../lib/bookingApi";
import { formatDate, formatDateTime, formatMoney, formatTimeRange, formatWait } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { serviceFields } from "../../lib/visit";
import { useMe } from "../auth/useAuth";
import { sendBooking } from "./attempt";
import type { StepProps } from "./BookingFlowPage";
import { cancellationText, reschedulesText } from "./bookingText";
import { flowPath, type Visit } from "./choices";
import { bookingFailure, quoteFailure, type BookingFailure } from "./outcome";
import { useFinishFlow, useFlowState, type FlowState } from "./useFinishFlow";

type Props = StepProps & { service: Visit };

function TermsSummary({ quote, zone }: { quote: Quote; zone: string }) {
  const money = (m: Quote["total"]) => formatMoney(m.amount_minor, m.currency);
  return (
    <ul className="stack stack--tight plain-list">
      <li>Total {money(quote.total)}</li>
      <li>{quote.deposit.amount_minor > 0 ? `Deposit ${money(quote.deposit)}` : "No deposit"}</li>
      <li>{cancellationText(quote.cancellation.cutoff_at, quote.cancellation.late_consequence, zone)}</li>
      <li>{reschedulesText(quote.reschedule_limit)}</li>
    </ul>
  );
}

function LimitArea({ failure, retryIn, onChooseTime, onRetry }: {
  failure: Extract<BookingFailure, { go: "stay" }>;
  retryIn: number;
  onChooseTime: () => void;
  onRetry: () => void;
}) {
  if (failure.retryAfterSeconds !== undefined && retryIn === 0) {
    return null;
  }
  const { limit } = failure;
  const message =
    failure.retryAfterSeconds !== undefined ? fillMessage(messages.rateLimited, { wait: formatWait(retryIn) }) : limit.message;
  return (
    <Notice
      tone="danger"
      role="alert"
      action={
        limit.link || limit.chooseTime || failure.retry ? (
          <span className="cluster">
            {limit.link ? <Link to={limit.link.to}>{limit.link.label}</Link> : null}
            {limit.chooseTime ? (
              <Button variant="secondary" onClick={onChooseTime}>
                {messages.chooseAnotherTime}
              </Button>
            ) : null}
            {failure.retry ? (
              <Button variant="secondary" onClick={onRetry}>
                {messages.retry}
              </Button>
            ) : null}
          </span>
        ) : undefined
      }
    >
      {message}
    </Notice>
  );
}

function Review({ page, choices, service, change, sendBack, user, attendees }: Props & { user: User; attendees: Attendee[] }) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { writesDisabled } = useConnectivity();
  const { depth = 0 } = useFlowState();
  const finish = useFinishFlow();
  const [sending, setSending] = useState(false);
  const [failure, setFailure] = useState<BookingFailure | null>(null);
  const [failedAt, setFailedAt] = useState(0);
  const [oldTerms, setOldTerms] = useState<Quote | null>(null);
  const zone = page.time_zone;

  // The customer is the default; an unknown ID in the address falls back too.
  const attendee = attendees.find((a) => a.id === choices.attendeeId) ?? attendees.find((a) => a.kind === "self") ?? attendees[0];
  const request = {
    provider_id: page.id,
    ...serviceFields(choices.serviceIds),
    option_ids: choices.optionIds,
    ...(choices.staffId ? { staff_id: choices.staffId } : {}),
    start: choices.start,
    attendee_id: attendee?.id ?? "",
  };
  const quoteKey = ["quote", request] as const;
  const quote = useQuery({
    queryKey: quoteKey,
    queryFn: () => bookingApi.quote(request),
    enabled: attendee !== undefined,
    // The terms on screen are the ones that get accepted: never swap them silently.
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
  });

  const ctx = { slug: page.slug, attendeeName: attendee?.display_name ?? "" };
  const quoteProblem = quote.error ? quoteFailure(quote.error, ctx) : null;
  const problem = failure ?? quoteProblem;
  const leaveTo = problem && (problem.go === "time" || problem.go === "service") ? problem.go : null;
  const leaveWhy = problem && (problem.go === "time" || problem.go === "service") ? problem.message : "";
  useEffect(() => {
    if (leaveTo) {
      // The list this time or service came from is out of date.
      void queryClient.invalidateQueries({ queryKey: [leaveTo === "time" ? "availability" : "public-provider"] });
      sendBack(leaveTo, leaveWhy);
    }
  }, [leaveTo, leaveWhy, queryClient, sendBack]);

  const retryIn = useRetryCountdown(failure?.go === "stay" ? failure.retryAfterSeconds : undefined, failedAt);

  const option = service.options.filter((o) => choices.optionIds.includes(o.id));
  const staffName = page.staff.find((s) => s.id === choices.staffId)?.display_name ?? messages.anyStaff;
  const q = quote.data;

  const confirm = async () => {
    if (!q || !attendee) {
      return;
    }
    setSending(true);
    setFailure(null);
    try {
      const booking = await sendBooking({
        userId: user.id,
        slug: page.slug,
        request: { ...request, policy_version_id: q.policy_version_id, accepted_total_minor: q.total.amount_minor },
        summary: {
          providerName: page.name,
          serviceName: service.name,
          staffName,
          attendeeName: attendee.display_name,
          timeZone: zone,
        },
        reviewPath: flowPath(page.slug, choices),
      });
      queryClient.setQueryData(["booking", booking.id], booking);
      void queryClient.invalidateQueries({ queryKey: ["bookings"] });
      void queryClient.invalidateQueries({ queryKey: ["availability"] });
      finish(booking.id);
    } catch (error) {
      const outcome = bookingFailure(error, ctx);
      setFailedAt(Date.now());
      if (outcome.go === "unknown") {
        const restart = flowPath(page.slug, { ...choices, step: "time" });
        navigate("/book/unknown", { state: { depth: depth + 1, restart } satisfies FlowState });
        return;
      }
      if (outcome.go === "terms") {
        setOldTerms(q);
        await quote.refetch();
      } else {
        setFailure(outcome);
      }
      setSending(false);
    }
  };

  if (leaveTo) {
    return <Skeleton />;
  }
  // Each service has its own line, unless a price has changed since the list was loaded.
  const priced = q && q.price.amount_minor !== service.price.amount_minor ? [{ ...service, price: q.price }] : service.parts;
  const blocked = problem?.go === "stay" && (problem.retryAfterSeconds === undefined || retryIn > 0);
  const money = (m: Quote["total"]) => formatMoney(m.amount_minor, m.currency);

  return (
    <div className="stack">
      {attendees.length > 1 ? (
        <fieldset className="choices">
          <legend>Who is this for?</legend>
          {attendees.map((a) => (
            <label className="choice" key={a.id}>
              <input
                type="radio"
                name="attendee"
                checked={a.id === attendee?.id}
                disabled={sending}
                onChange={() => {
                  setFailure(null);
                  change({ attendeeId: a.id });
                }}
              />
              <span className="choice__text">
                <strong>{a.display_name}</strong>
                {a.relationship ? <span className="small muted">{a.relationship}</span> : null}
              </span>
            </label>
          ))}
        </fieldset>
      ) : (
        <p>
          Booking for <strong>{attendee?.display_name}</strong>
        </p>
      )}

      <div className="grid items-start gap-4 xl:grid-cols-2">
      <dl className="facts card">
        <dt>{service.parts.length > 1 ? "Services" : "Service"}</dt>
        <dd>{[service.name, ...option.map((o) => o.name)].join(", ")}</dd>
        <dt>Staff</dt>
        <dd>{staffName}</dd>
        <dt>Date</dt>
        <dd>{formatDate(choices.start, zone)}</dd>
        <dt>Time</dt>
        <dd>
          {q ? formatTimeRange(q.appointment.start, q.appointment.end, zone) : formatDateTime(choices.start, zone)}
        </dd>
        <dt>Place</dt>
        <dd>
          {page.landmark}, {page.sub_city}
        </dd>
      </dl>

      {quote.isPending ? <Skeleton rows={2} /> : null}
      {q ? (
          <dl className="facts card tabular">
            {priced.map((s) => (
              <Fragment key={s.id}>
                <dt>{s.name}</dt>
                <dd>{money(s.price)}</dd>
              </Fragment>
            ))}
            {option.length > 0 ? (
              <>
                <dt>Options</dt>
                <dd>{money(q.options_total)}</dd>
              </>
            ) : null}
            <dt>Total</dt>
            <dd>
              <strong>{money(q.total)}</strong>
            </dd>
            {q.deposit.amount_minor > 0 ? (
              <>
                <dt>Deposit now</dt>
                <dd>{money(q.deposit)}</dd>
                <dt>Balance at the business</dt>
                <dd>{money(q.balance)}</dd>
              </>
            ) : null}
          </dl>
      ) : null}
      </div>
      {q ? (
        <>
          {q.deposit_deadline_at ? (
            <section className="stack stack--tight" aria-labelledby="deposit-title">
              <h2 id="deposit-title">Deposit</h2>
              <p>
                {fillMessage(messages.payDepositBy, { deadline: formatDateTime(q.deposit_deadline_at, zone) })}{" "}
                {fillMessage(messages.heldUntil, { deadline: formatDateTime(q.deposit_deadline_at, zone) })}
              </p>
              {page.payment_instructions ? <p className="prewrap">{page.payment_instructions}</p> : null}
            </section>
          ) : null}
          {q.booking_mode === "approval" && q.expires_at ? (
            <p>{fillMessage(messages.replyBy, { deadline: formatDateTime(q.expires_at, zone) })}</p>
          ) : null}
          <section className="stack stack--tight" aria-labelledby="changes-title">
            <h2 id="changes-title">Changing your mind</h2>
            <p>{cancellationText(q.cancellation.cutoff_at, q.cancellation.late_consequence, zone)}</p>
            <p>{reschedulesText(q.reschedule_limit)}</p>
          </section>
        </>
      ) : null}

      {problem?.go === "stay" ? (
        <LimitArea
          failure={problem}
          retryIn={retryIn}
          onChooseTime={() => sendBack("time", "")}
          onRetry={() => void quote.refetch()}
        />
      ) : null}
      <div className="flow-foot">
        <span />
        <Button
          loading={sending}
          disabled={!q || quote.isFetching || quote.isError || blocked || writesDisabled}
          onClick={() => void confirm()}
        >
          Confirm booking
        </Button>
      </div>

      {oldTerms && q && !quote.isFetching && !quote.isError ? (
        <Modal title={messages.termsChanged} onClose={() => navigate(`/p/${page.slug}`)}>
          <p>{messages.termsChangedHint}</p>
          <div className="terms-compare">
            <section>
              <h3>Before</h3>
              <TermsSummary quote={oldTerms} zone={zone} />
            </section>
            <section>
              <h3>Now</h3>
              <TermsSummary quote={q} zone={zone} />
            </section>
          </div>
          <div className="cluster">
            <Button onClick={() => setOldTerms(null)}>{messages.continueNewTerms}</Button>
            <Button variant="secondary" onClick={() => navigate(`/p/${page.slug}`)}>
              {messages.goBack}
            </Button>
          </div>
        </Modal>
      ) : null}
    </div>
  );
}

/** BKG-03 Review and confirm. Guests sign in first and return to this address. */
export function ReviewStep(props: Props) {
  const location = useLocation();
  const me = useMe();
  const attendees = useQuery({
    queryKey: ["attendees"],
    queryFn: async () => (await bookingApi.attendees()).items,
    enabled: Boolean(me.data),
  });
  if (me.data === null) {
    return <Navigate to={`/sign-in?return_to=${encodeURIComponent(location.pathname + location.search)}`} replace />;
  }
  return (
    <QueryView query={me}>
      {(user) =>
        user ? <QueryView query={attendees}>{(items) => <Review {...props} user={user} attendees={items} />}</QueryView> : null
      }
    </QueryView>
  );
}
