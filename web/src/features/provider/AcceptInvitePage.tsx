import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Navigate, useLocation, useNavigate, useParams } from "react-router-dom";

import { roleLabels } from "../../app/areas";
import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button, ButtonLink } from "../../components/Button";
import { EmptyState } from "../../components/EmptyState";
import { QueryView } from "../../components/QueryView";
import { Skeleton } from "../../components/Skeleton";
import { ApiError } from "../../lib/api";
import { deviceKeys, writeDevice } from "../../lib/device";
import { formatDateTime } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import { providerApi, type MemberInvite } from "../../lib/providerApi";
import { MEMBERSHIPS_QUERY_KEY, useMe } from "../auth/useAuth";
import { useWrite } from "./useWrite";

function InviteInvalid() {
  return (
    <section className="page page--narrow">
      <EmptyState title={messages.inviteInvalid} action={<ButtonLink to="/">{messages.goHome}</ButtonLink>} />
    </section>
  );
}

function Invite({ token, invite }: { token: string; invite: MemberInvite }) {
  const write = useWrite();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();

  const enter = async (providerId: string) => {
    writeDevice(deviceKeys.selectedProvider, providerId);
    await queryClient.invalidateQueries({ queryKey: MEMBERSHIPS_QUERY_KEY });
    navigate("/business/calendar", { replace: true });
  };

  const join = async () => {
    let alreadyIn: string | null = null;
    const membership = await write.run(async () => {
      try {
        return await providerApi.acceptInvite(token);
      } catch (error) {
        if (error instanceof ApiError && error.code === "ALREADY_MEMBER") {
          alreadyIn = String(error.details?.["provider_id"] ?? "");
        }
        throw error;
      }
    });
    if (membership) {
      showMessage(fillMessage(messages.inviteJoined, { name: invite.provider_name }));
      await enter(membership.provider.id);
    } else if (alreadyIn) {
      // 409 ALREADY_MEMBER: they are in already, so take them there (UFS PRV-29).
      await enter(alreadyIn);
    }
  };

  return (
    <section className="page page--narrow">
      <header className="page__header">
        <h1>Join {invite.provider_name}</h1>
        <p className="page__lede">
          You are invited as {roleLabels[invite.role].toLowerCase()}
          {invite.staff_display_name ? ` with the ${invite.staff_display_name} calendar` : ""}.
        </p>
      </header>
      {invite.role === "owner" ? (
        <p className="muted">Owners use two-step verification. You will set it up after joining if you have not yet.</p>
      ) : null}
      <p className="small muted">This invite expires {formatDateTime(invite.expires_at)}.</p>
      <ActionError failure={write.failure?.refresh ? { message: messages.inviteInvalid } : write.failure} />
      <div className="cluster">
        <Button loading={write.pending} disabled={!write.canRun} onClick={() => void join()}>
          Join
        </Button>
        <ButtonLink variant="quiet" to="/">
          Not now
        </ButtonLink>
      </div>
    </section>
  );
}

/** PRV-29 Accept member invite. */
export default function AcceptInvitePage() {
  const { token = "" } = useParams();
  const location = useLocation();
  const me = useMe();
  const invite = useQuery({
    queryKey: ["member-invite", token],
    queryFn: () => providerApi.getInvite(token),
    enabled: Boolean(me.data),
    retry: false,
  });

  if (me.isPending) {
    return <Skeleton />;
  }
  if (!me.data) {
    return <Navigate to={`/sign-in?return_to=${encodeURIComponent(location.pathname)}`} replace />;
  }
  if (invite.error instanceof ApiError && invite.error.status === 404) {
    return <InviteInvalid />;
  }
  return <QueryView query={invite}>{(data) => <Invite token={token} invite={data} />}</QueryView>;
}
