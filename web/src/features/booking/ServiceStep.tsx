import { useState } from "react";

import { Button } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { Notice } from "../../components/Notice";
import { formatMoney } from "../../lib/format";
import { messages } from "../../lib/messages";
import type { StepProps } from "./BookingFlowPage";
import { depositText } from "./bookingText";
import { totals } from "./choices";

/** BKG-01 Choose service and options. */
export function ServiceStep({ page, choices, service, change, next }: StepProps) {
  const [missing, setMissing] = useState(false);

  if (page.services.length === 0) {
    return <EmptyState title={messages.noServices} />;
  }
  const { optionIds } = choices;
  const sum = service ? totals(service, optionIds) : null;
  const toggle = (id: string) =>
    change({ optionIds: optionIds.includes(id) ? optionIds.filter((o) => o !== id) : [...optionIds, id].sort() });

  return (
    <form
      className="stack"
      onSubmit={(e) => {
        e.preventDefault();
        if (!service) {
          setMissing(true);
          return;
        }
        next({ step: "time", optionIds });
      }}
    >
      <fieldset className="choices">
        <legend>Service</legend>
        {page.services.map((s) => (
          <label className="choice" key={s.id}>
            <input
              type="radio"
              name="service"
              checked={s.id === service?.id}
              onChange={() => {
                setMissing(false);
                // Options, staff and time belong to the old service.
                change({ serviceId: s.id, optionIds: [], staffId: "", start: "" });
              }}
            />
            <span className="choice__text">
              <strong>{s.name}</strong>
              <span className="small muted tabular">
                {[`${s.duration_minutes} min`, formatMoney(s.price.amount_minor, s.price.currency), depositText(s)]
                  .filter(Boolean)
                  .join(", ")}
              </span>
            </span>
          </label>
        ))}
      </fieldset>

      {service && service.options.length > 0 ? (
        <fieldset className="choices">
          <legend>Options</legend>
          {service.options.map((o) => (
            <label className="choice" key={o.id}>
              <input type="checkbox" checked={optionIds.includes(o.id)} onChange={() => toggle(o.id)} />
              <span className="choice__text">
                <strong>{o.name}</strong>
                <span className="small muted tabular">
                  {o.extra_minutes} min more, {formatMoney(o.extra_price.amount_minor, o.extra_price.currency)}
                </span>
              </span>
            </label>
          ))}
        </fieldset>
      ) : null}

      {missing ? (
        <Notice tone="danger" role="alert">
          {messages.serviceRequired}
        </Notice>
      ) : null}
      <div className="flow-foot">
        <p className="tabular" aria-live="polite">
          {service && sum ? (
            <>
              <strong>{formatMoney(sum.amountMinor, service.price.currency)}</strong>
              <span className="muted">, {sum.minutes} min</span>
            </>
          ) : null}
        </p>
        <Button type="submit">Continue</Button>
      </div>
    </form>
  );
}
