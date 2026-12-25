import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";

import { ButtonLink } from "../../components/Button";
import { Icon } from "../../components/Icon";
import { Notice } from "../../components/Notice";
import { QueryView } from "../../components/QueryView";
import { fillMessage, messages } from "../../lib/messages";
import { providerApi } from "../../lib/providerApi";
import { applicationStatus } from "./applicationText";
import { BusinessGate } from "./BusinessGate";
import { providerKeys } from "./business";
import { setupSteps } from "./setupSteps";

function Step({ to, label, hint, done, status }: { to: string; label: string; hint: string; done: boolean; status?: string }) {
  return (
    <li className="setup-step">
      <span className="setup-mark" data-done={done} aria-hidden="true">
        {done ? <Icon name="check" /> : null}
      </span>
      <div className="list__main">
        <Link to={to}>{label}</Link>
        <span className="small muted">{hint}</span>
      </div>
      <span className={done ? "chip chip--success" : "chip"}>{status ?? (done ? messages.stepDone : messages.stepToDo)}</span>
    </li>
  );
}

function Setup({ providerId, name }: { providerId: string; name: string }) {
  // Done states refresh whenever the owner comes back from a step.
  const query = useQuery({
    queryKey: providerKeys.setup(providerId),
    queryFn: async () => {
      const [setup, application] = await Promise.all([providerApi.setup(providerId), providerApi.application(providerId)]);
      return { items: setup.items, application };
    },
    staleTime: 0,
    refetchOnMount: "always",
  });
  return (
    <section className="page page--narrow">
      <header className="page__header">
        <h1>{messages.setup}</h1>
        <p>{name}</p>
      </header>
      <QueryView query={query} home="/business/calendar">
        {({ items, application }) => {
          const approved = application?.status === "approved";
          const total = items.length + 1;
          const done = items.filter((i) => i.done).length + (approved ? 1 : 0);
          return (
            <>
              {done === total ? (
                <Notice tone="success" action={<ButtonLink to="/business/calendar">{messages.openCalendar}</ButtonLink>}>
                  <strong>{messages.setupReady}</strong>
                </Notice>
              ) : (
                <div className="stack stack--tight">
                  <p id="setup-progress">{fillMessage(messages.setupProgress, { done, total })}</p>
                  <progress className="setup-progress" aria-labelledby="setup-progress" value={done} max={total} />
                </div>
              )}
              <ul className="list card">
                {items.map((item) => (
                  <Step key={item.key} {...setupSteps[item.key]} done={item.done} />
                ))}
                <Step
                  to="/business/application"
                  label={messages.application}
                  hint={messages.stepApplicationHint}
                  done={approved}
                  status={applicationStatus(application)}
                />
              </ul>
            </>
          );
        }}
      </QueryView>
    </section>
  );
}

/** PRV-03 Setup checklist. */
export default function SetupPage() {
  return <BusinessGate ownerOnly>{(b) => <Setup key={b.provider.id} providerId={b.provider.id} name={b.provider.name} />}</BusinessGate>;
}
