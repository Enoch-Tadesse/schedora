import { useState } from "react";

import { Button } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { Notice } from "../../components/Notice";
import { formatMoney } from "../../lib/format";
import { messages } from "../../lib/messages";
import { canJoin, MAX_SERVICES } from "../../lib/visit";
import type { StepProps } from "./BookingFlowPage";
import { depositText } from "./bookingText";
import { totals } from "./choices";

/** BKG-01 Choose services and options. */
export function ServiceStep({ page, choices, service, change, next }: StepProps) {
  const [missing, setMissing] = useState(false);

  if (page.services.length === 0) {
    return <EmptyState title={messages.noServices} />;
  }
  const { serviceIds, optionIds } = choices;
  const chosen = service?.parts ?? [];
  const withOptions = chosen.filter((s) => s.options.length > 0);
  const several = page.services.length > 1;
  const sum = service ? totals(service, optionIds) : null;
  const toggle = (id: string) =>
    change({ optionIds: optionIds.includes(id) ? optionIds.filter((o) => o !== id) : [...optionIds, id].sort() });

  const toggleService = (id: string) => {
    setMissing(false);
    // The visit gets another length, so its time is chosen again.
    change({ serviceIds: serviceIds.includes(id) ? serviceIds.filter((s) => s !== id) : [...serviceIds, id], start: "" });
  };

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
      <fieldset className="choices" aria-describedby={several ? "several-services" : undefined}>
        <legend>{several ? "Services" : "Service"}</legend>
        {several ? (
          <p className="small muted" id="several-services">
            {messages.severalServices}
          </p>
        ) : null}
        {page.services.map((s) => {
          const checked = chosen.includes(s);
          const refused = !checked && !canJoin(chosen, s);
          return (
            <label className="choice" key={s.id}>
              <input type="checkbox" checked={checked} disabled={refused} onChange={() => toggleService(s.id)} />
              <span className="choice__text">
                <strong>{s.name}</strong>
                <span className="small muted tabular">
                  {[`${s.duration_minutes} min`, formatMoney(s.price.amount_minor, s.price.currency), depositText(s)]
                    .filter(Boolean)
                    .join(", ")}
                </span>
                {refused ? (
                  <span className="small muted">
                    {chosen.length >= MAX_SERVICES ? messages.mostServices : messages.bookSeparately}
                  </span>
                ) : null}
              </span>
            </label>
          );
        })}
      </fieldset>

      {withOptions.map((s) => (
        <fieldset className="choices" key={s.id}>
          <legend>{chosen.length > 1 ? `Options for ${s.name}` : "Options"}</legend>
          {s.options.map((o) => (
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
      ))}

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
