import { useRef, useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router-dom";

import { Notice } from "../../components/Notice";
import { roleLabels } from "../../app/areas";
import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { Field, SelectField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { QueryView } from "../../components/QueryView";
import { useFocusFirstError } from "../../hooks/useFocusFirstError";
import { ApiError } from "../../lib/api";
import { formatDateTime } from "../../lib/format";
import { messages } from "../../lib/messages";
import { providerApi, type Member, type MemberInviteCreated, type Staff } from "../../lib/providerApi";
import { useMe } from "../auth/useAuth";
import { BusinessGate } from "./BusinessGate";
import { providerKeys, useMembers, useStaff } from "./business";
import { useWrite } from "./useWrite";

type InviteRole = "owner" | "receptionist" | "staff";

/** PRV-28 Invite a member: create a 7-day link, then copy or share it. */
export function InviteModal({
  providerId,
  staff,
  presetStaffId,
  onClose,
}: {
  providerId: string;
  staff: Staff[];
  presetStaffId?: string;
  onClose: () => void;
}) {
  const [role, setRole] = useState<InviteRole>(presetStaffId ? "staff" : "receptionist");
  const [staffId, setStaffId] = useState(presetStaffId ?? "");
  const [created, setCreated] = useState<MemberInviteCreated | null>(null);
  const write = useWrite();
  const { showMessage } = useTopMessage();

  const onCreate = async (e: FormEvent) => {
    e.preventDefault();
    if (role === "staff" && !staffId) {
      write.setFieldErrors({ staff_id: messages.staffRequired });
      return;
    }
    const link = await write.run(() =>
      providerApi.createInvite(providerId, { role, staff_id: role === "receptionist" || !staffId ? null : staffId }),
    );
    if (link) {
      setCreated(link);
    }
  };

  const copy = async () => {
    if (!created) return;
    try {
      await navigator.clipboard.writeText(created.invite_url);
      showMessage(messages.copied);
    } catch {
      showMessage(messages.copyFailed);
    }
  };

  const share = async () => {
    if (!created) return;
    try {
      await navigator.share({ title: "Join on Schedora", url: created.invite_url });
    } catch {
      // The person closed the share sheet; nothing to report.
    }
  };

  if (created) {
    return (
      <Modal title="Invite link" onClose={onClose}>
        <p>Send this link to the person you are inviting. It works once.</p>
        <Field label="Link" readOnly value={created.invite_url} onFocus={(e) => e.currentTarget.select()} />
        <p className="small muted">Expires {formatDateTime(created.expires_at)}</p>
        <div className="cluster">
          <Button onClick={() => void copy()}>Copy</Button>
          {typeof navigator.share === "function" ? (
            <Button variant="secondary" onClick={() => void share()}>
              Share
            </Button>
          ) : null}
          <Button variant="quiet" onClick={onClose}>
            {messages.close}
          </Button>
        </div>
      </Modal>
    );
  }

  return (
    <Modal title="Invite a member" onClose={onClose}>
      <form className="stack" noValidate onSubmit={(e) => void onCreate(e)}>
        <SelectField label="Role" value={role} error={write.fieldError("role")} onChange={(e) => setRole(e.target.value as InviteRole)}>
          <option value="receptionist">{roleLabels.receptionist}</option>
          <option value="staff">{roleLabels.staff}</option>
          <option value="owner">{roleLabels.owner}</option>
        </SelectField>
        {role !== "receptionist" ? (
          <SelectField
            label={role === "staff" ? "Staff calendar" : "Staff calendar (optional)"}
            hint={role === "owner" ? "For an owner who also serves customers" : undefined}
            value={staffId}
            error={write.fieldError("staff_id")}
            onChange={(e) => setStaffId(e.target.value)}
          >
            <option value="">{role === "staff" ? "Choose a calendar" : "None"}</option>
            {staff
              .filter((s) => !s.membership_id)
              .map((s) => (
                <option key={s.id} value={s.id}>
                  {s.display_name}
                </option>
              ))}
          </SelectField>
        ) : null}
        <ActionError failure={write.failure} />
        <div className="cluster">
          <Button type="submit" loading={write.pending} disabled={!write.canRun}>
            Create link
          </Button>
          <Button variant="quiet" onClick={onClose}>
            {messages.cancel}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

/** PRV-42 Remove member. */
function RemoveMemberModal({
  providerId,
  member,
  onClose,
}: {
  providerId: string;
  member: Member;
  onClose: () => void;
}) {
  const write = useWrite();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const [conflict, setConflict] = useState<string | null>(null);

  const remove = async () => {
    setConflict(null);
    const done = await write.run(async () => {
      try {
        return await providerApi.removeMember(providerId, member.membership_id);
      } catch (error) {
        if (error instanceof ApiError && error.code === "LAST_OWNER") setConflict(messages.lastOwner);
        if (error instanceof ApiError && error.code === "FUTURE_BOOKINGS_EXIST") setConflict(messages.futureBookingsExist);
        throw error;
      }
    });
    if (done) {
      await queryClient.invalidateQueries({ queryKey: providerKeys.all(providerId) });
      showMessage(messages.removed);
      onClose();
    }
  };

  return (
    <Modal title={`Remove ${member.user.display_name}?`} onClose={onClose}>
      <p>
        {roleLabels[member.role]}. They lose access to this business on their next request.
      </p>
      {member.staff_id ? <p className="muted">{messages.staffCalendarStays}</p> : null}
      {conflict ? (
        <Notice tone="danger" role="alert">
          {conflict}
          {member.staff_id && conflict === messages.futureBookingsExist ? (
            <>
              {" "}
              <Link to={`/business/team/staff/${encodeURIComponent(member.staff_id)}`}>Open their calendar</Link>
            </>
          ) : null}
        </Notice>
      ) : (
        <ActionError failure={write.failure} />
      )}
      <div className="cluster">
        <Button variant="danger" loading={write.pending} disabled={!write.canRun} onClick={() => void remove()}>
          Remove
        </Button>
        <Button variant="quiet" onClick={onClose}>
          {messages.cancel}
        </Button>
      </div>
    </Modal>
  );
}

function AddStaffForm({ providerId }: { providerId: string }) {
  const [name, setName] = useState("");
  const write = useWrite();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const form = useRef<HTMLFormElement>(null);
  useFocusFirstError(form, write.attempt);

  const onSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim()) {
      write.setFieldErrors({ display_name: "Enter a name" });
      return;
    }
    const staff = await write.run(() => providerApi.createStaff(providerId, name.trim()));
    if (staff) {
      await queryClient.invalidateQueries({ queryKey: providerKeys.staff(providerId) });
      showMessage(messages.created);
      navigate(`/business/team/staff/${encodeURIComponent(staff.id)}`);
    }
  };

  return (
    <form ref={form} className="stack" noValidate onSubmit={(e) => void onSubmit(e)} aria-label="Add a staff calendar">
      <Field
        label="Staff name"
        value={name}
        maxLength={80}
        error={write.fieldError("display_name")}
        onChange={(e) => setName(e.target.value)}
      />
      <ActionError failure={write.failure} />
      <div className="cluster">
        <Button type="submit" variant="secondary" loading={write.pending} disabled={!write.canRun}>
          Add staff calendar
        </Button>
      </div>
    </form>
  );
}

function Team({ providerId }: { providerId: string }) {
  const staff = useStaff(providerId);
  const members = useMembers(providerId);
  const me = useMe();
  const [inviting, setInviting] = useState(false);
  const [removing, setRemoving] = useState<Member | null>(null);
  const memberName = (membershipId: string | null) =>
    members.data?.find((m) => m.membership_id === membershipId)?.user.display_name;

  return (
    <section className="page">
      <header className="page__header">
        <h1>Team</h1>
      </header>

      <div className="columns columns--wide">
        <section className="card stack" aria-labelledby="staff-heading">
          <h2 id="staff-heading">Staff calendars</h2>
          <QueryView query={staff} home="/business/calendar">
            {(items) =>
              items.length === 0 ? (
                <p className="muted">Add a calendar for each person who serves customers.</p>
              ) : (
                <ul className="list">
                  {items.map((s) => (
                    <li key={s.id} className="list__row">
                      <div className="list__main">
                        <Link to={`/business/team/staff/${encodeURIComponent(s.id)}`}>
                          <strong>{s.display_name}</strong>
                        </Link>
                        <span className="small muted">
                          {s.membership_id ? `Linked to ${memberName(s.membership_id) ?? "a member"}` : "Not linked"},{" "}
                          {s.service_ids.length} {s.service_ids.length === 1 ? "service" : "services"}
                        </span>
                      </div>
                    </li>
                  ))}
                </ul>
              )
            }
          </QueryView>
          <AddStaffForm providerId={providerId} />
        </section>

        <section className="card stack" aria-labelledby="members-heading">
          <h2 id="members-heading">Members</h2>
          <QueryView query={members} home="/business/calendar">
            {(items) => (
              <ul className="list">
                {items.map((m) => (
                  <li key={m.membership_id} className="list__row">
                    <div className="list__main">
                      <strong>
                        {m.user.display_name}
                        {m.user.id === me.data?.id ? " (you)" : ""}
                      </strong>
                      <span className="small muted">{roleLabels[m.role]}</span>
                    </div>
                    <Button variant="quiet" onClick={() => setRemoving(m)}>
                      Remove
                    </Button>
                  </li>
                ))}
              </ul>
            )}
          </QueryView>
          <div className="cluster">
            <Button onClick={() => setInviting(true)} disabled={!staff.data}>
              Invite a member
            </Button>
          </div>
        </section>
      </div>

      {inviting && staff.data ? (
        <InviteModal providerId={providerId} staff={staff.data} onClose={() => setInviting(false)} />
      ) : null}
      {removing ? <RemoveMemberModal providerId={providerId} member={removing} onClose={() => setRemoving(null)} /> : null}
    </section>
  );
}

/** PRV-26 Team (owner). */
export default function TeamPage() {
  return <BusinessGate ownerOnly>{(b) => <Team providerId={b.provider.id} />}</BusinessGate>;
}
