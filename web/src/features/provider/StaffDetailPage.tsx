import { useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router-dom";

import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button, ButtonLink } from "../../components/Button";
import { Field } from "../../components/Field";
import { QueryView } from "../../components/QueryView";
import { NotFoundPage } from "../../components/StatusPages";
import { fillMessage, messages } from "../../lib/messages";
import { providerApi, type Service, type Staff } from "../../lib/providerApi";
import { newDraft, REVIEW_PATH, type SchedulesState } from "../schedules/draft";
import { useEligibilityChange } from "../schedules/useEligibilityChange";
import { BusinessGate } from "./BusinessGate";
import { providerKeys, useMembers, useServices, useStaff } from "./business";
import { FeedLinkModal } from "./FeedLinkModal";
import { InviteModal } from "./TeamPage";
import { useWrite } from "./useWrite";

function RenameForm({ providerId, staff }: { providerId: string; staff: Staff }) {
  const [name, setName] = useState(staff.display_name);
  const write = useWrite();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const onSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim()) {
      write.setFieldErrors({ display_name: "Enter a name" });
      return;
    }
    const saved = await write.run(() => providerApi.updateStaff(providerId, staff.id, name.trim()));
    if (saved) {
      await queryClient.invalidateQueries({ queryKey: providerKeys.staff(providerId) });
      showMessage(messages.saved);
    }
  };
  return (
    <form className="stack" noValidate onSubmit={(e) => void onSubmit(e)}>
      <Field label="Name" value={name} maxLength={80} error={write.fieldError("display_name")} onChange={(e) => setName(e.target.value)} />
      <ActionError failure={write.failure} />
      <div className="cluster">
        <Button type="submit" variant="secondary" loading={write.pending} disabled={!write.canRun || name === staff.display_name}>
          Save name
        </Button>
      </div>
    </form>
  );
}

/** The services this person performs. Taking one away may need a review first. */
function ServiceChoice({ providerId, staff, services }: { providerId: string; staff: Staff; services: Service[] }) {
  const change = useEligibilityChange(providerId);
  const toggle = (serviceId: string, performs: boolean) =>
    change.start(serviceId, [{ staff, performs }], `/business/team/staff/${encodeURIComponent(staff.id)}`);
  return (
    <>
      <ul className="list">
        {services.map((service) => (
          <li key={service.id}>
            <label className="check-row">
              <input
                type="checkbox"
                checked={service.eligible_staff_ids.includes(staff.id)}
                disabled={!change.canRun}
                onChange={(e) => void toggle(service.id, e.target.checked)}
              />
              <span>{service.name}</span>
            </label>
          </li>
        ))}
      </ul>
      <ActionError failure={change.failure} retryIn={change.retryIn} />
    </>
  );
}

/** Owners record an absence or take the calendar away; both go through PRV-21. */
function StaffActions({ providerId, staff }: { providerId: string; staff: Staff }) {
  const navigate = useNavigate();
  const absence: SchedulesState = { editor: { kind: "time-off", staffId: staff.id, absent: true } };
  return (
    <section className="card stack" aria-labelledby="remove-heading">
      <h2 id="remove-heading">{messages.removeStaff}</h2>
      <p className="muted">{messages.removeStaffHint}</p>
      <div className="cluster">
        <ButtonLink variant="secondary" to={`/business/schedules?staff=${encodeURIComponent(staff.id)}`} state={absence}>
          {messages.markAbsent}
        </ButtonLink>
        <Button
          variant="danger"
          onClick={() =>
            navigate(REVIEW_PATH, {
              state: newDraft({
                providerId,
                summary: [fillMessage(messages.removeStaffChange, { name: staff.display_name })],
                changes: [{ type: "remove_staff", staff_id: staff.id }],
                back: "/business/team",
              }),
            })
          }
        >
          {messages.removeStaff}
        </Button>
      </div>
    </section>
  );
}

function StaffDetail({ providerId, staffId, owner }: { providerId: string; staffId: string; owner: boolean }) {
  const staff = useStaff(providerId);
  const services = useServices(providerId);
  const members = useMembersIf(providerId, owner);
  const [inviting, setInviting] = useState(false);
  const [feedOpen, setFeedOpen] = useState(false);

  return (
    <QueryView query={staff} home="/business/calendar">
      {(items) => {
        const s = items.find((x) => x.id === staffId);
        if (!s) {
          return <NotFoundPage home="/business/calendar" />;
        }
        const linked = members?.find((m) => m.membership_id === s.membership_id);
        return (
          <section className="page page--narrow">
            <header className="page__header">
              <h1>{s.display_name}</h1>
            </header>
            {owner ? <RenameForm key={s.display_name} providerId={providerId} staff={s} /> : null}
            {owner ? (
              <section className="card stack" aria-labelledby="member-heading">
                <h2 id="member-heading">Linked member</h2>
                {s.membership_id ? (
                  <p>{linked?.user.display_name ?? "Linked"}</p>
                ) : (
                  <div className="cluster">
                    <span className="muted">Not linked</span>
                    <Button variant="secondary" onClick={() => setInviting(true)}>
                      Invite
                    </Button>
                  </div>
                )}
              </section>
            ) : null}
            <section className="card stack" aria-labelledby="services-heading">
              <h2 id="services-heading">Services</h2>
              <QueryView query={services}>
                {(list) =>
                  list.length === 0 ? (
                    <p className="muted">No services yet.</p>
                  ) : owner ? (
                    <ServiceChoice providerId={providerId} staff={s} services={list} />
                  ) : (
                    <ul className="list">
                      {list
                        .filter((svc) => svc.eligible_staff_ids.includes(s.id))
                        .map((svc) => (
                          <li key={svc.id}>{svc.name}</li>
                        ))}
                    </ul>
                  )
                }
              </QueryView>
            </section>
            <p>
              <Link to={`/business/schedules?staff=${encodeURIComponent(s.id)}`}>Working hours and time off</Link>
            </p>
            <div>
              <Button variant="secondary" onClick={() => setFeedOpen(true)}>
                {messages.getFeedLink}
              </Button>
            </div>
            {owner ? <StaffActions providerId={providerId} staff={s} /> : null}
            {feedOpen ? <FeedLinkModal providerId={providerId} staffId={s.id} onClose={() => setFeedOpen(false)} /> : null}
            {inviting ? (
              <InviteModal providerId={providerId} staff={items} presetStaffId={s.id} onClose={() => setInviting(false)} />
            ) : null}
          </section>
        );
      }}
    </QueryView>
  );
}

/** Members are owner-only; staff viewing their own page skip the read. */
function useMembersIf(providerId: string, owner: boolean) {
  const members = useMembers(providerId, owner);
  return members.data;
}

/** PRV-27 Staff detail: owners edit; staff see their own page. */
export default function StaffDetailPage() {
  const { staffId = "" } = useParams();
  return (
    <BusinessGate>
      {(b) =>
        b.role === "receptionist" || (b.role === "staff" && b.staff_id !== staffId) ? (
          <NotFoundPage home="/business/calendar" />
        ) : (
          <StaffDetail providerId={b.provider.id} staffId={staffId} owner={b.role === "owner"} />
        )
      }
    </BusinessGate>
  );
}
