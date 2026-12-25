import { useState } from "react";
import { Link } from "react-router-dom";

import { Badge } from "@/components/ui/badge";
import { ButtonLink } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { QueryView } from "../../components/QueryView";
import { formatMoney } from "../../lib/format";
import { messages } from "../../lib/messages";
import type { PolicyVersion, Provider, Service } from "../../lib/providerApi";
import { BusinessGate } from "./BusinessGate";
import { reasonLabels, usePolicies, useProvider, useServices } from "./business";

/** The deposit a service takes under its effective policy, as text; null when none. */
function depositText(service: Service, policies: PolicyVersion[] | undefined, provider: Provider | undefined) {
  const policyId = service.policy_version_id ?? provider?.default_policy_version_id;
  const policy = policies?.find((p) => p.id === policyId);
  if (!policy || policy.deposit_type === "none") {
    return null;
  }
  if (policy.deposit_type === "fixed") {
    return `${formatMoney(policy.deposit_value, service.price.currency)} deposit`;
  }
  return `${policy.deposit_value / 100}% deposit`;
}

function ServiceRow({ service, deposit, owner }: { service: Service; deposit: string | null; owner: boolean }) {
  const staff = service.eligible_staff_ids.length;
  const facts = [
    `${service.duration_minutes} min`,
    formatMoney(service.price.amount_minor, service.price.currency),
    deposit,
    `${staff} ${staff === 1 ? "staff member" : "staff members"}`,
  ].filter(Boolean);
  return (
    <li className="list__row">
      <div className="list__main">
        {owner ? (
          <Link to={`/business/services/${encodeURIComponent(service.id)}`}>
            <strong>{service.name}</strong>
          </Link>
        ) : (
          <strong>{service.name}</strong>
        )}
        <span className="small muted tabular">{facts.join(", ")}</span>
        {service.not_bookable_reasons.length > 0 ? (
          <span className="small">
            Not bookable:{" "}
            {service.not_bookable_reasons.map((r, i) => (
              <span key={r}>
                {i > 0 ? ", " : ""}
                {r === "needs_payment_instructions" && owner ? (
                  <Link to="/business/settings">{reasonLabels[r]}</Link>
                ) : (
                  (reasonLabels[r] ?? r)
                )}
              </span>
            ))}
          </span>
        ) : null}
      </div>
      <div className="cluster">
        {service.sensitive ? <Badge>Discreet</Badge> : null}
        {service.bookable ? <Badge variant="success">Bookable</Badge> : <Badge variant="warning">Not bookable</Badge>}
      </div>
    </li>
  );
}

function ServicesList({ providerId, owner }: { providerId: string; owner: boolean }) {
  const [showDeleted, setShowDeleted] = useState(false);
  const services = useServices(providerId, showDeleted);
  const provider = useProvider(providerId, owner);
  const policies = usePolicies(providerId, owner);

  return (
    <section className="page">
      <div className="page__top">
        <h1>Services</h1>
        {owner ? (
          <div className="cluster">
            <label className="check-row mr-2">
              <input type="checkbox" checked={showDeleted} onChange={(e) => setShowDeleted(e.target.checked)} />
              <span>Show deleted</span>
            </label>
            <ButtonLink to="/business/services/new">New service</ButtonLink>
          </div>
        ) : null}
      </div>
      <QueryView query={services} home="/business/calendar">
        {(items) =>
          items.length === 0 ? (
            <EmptyState
              title={messages.servicesEmpty}
              action={owner ? <ButtonLink to="/business/services/new">New service</ButtonLink> : undefined}
            />
          ) : (
            <ul className="list card">
              {items.map((s) => (
                <ServiceRow
                  key={s.id}
                  service={s}
                  owner={owner}
                  deposit={owner ? depositText(s, policies.data, provider.data) : null}
                />
              ))}
            </ul>
          )
        }
      </QueryView>
    </section>
  );
}

/** PRV-22 Services: owners edit, receptionists and staff read. */
export default function ServicesPage() {
  return (
    <BusinessGate>
      {(b) => <ServicesList providerId={b.provider.id} owner={b.role === "owner"} />}
    </BusinessGate>
  );
}
