import { useEffect, useState, type FormEvent } from "react";
import { Link, Navigate, useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";

import { ApiError, authApi, type User } from "../../lib/api";
import { messages } from "../../lib/messages";
import { RecoveryCodesModal } from "../auth/RecoveryCodesModal";
import { ME_QUERY_KEY, useMe, useMemberships } from "../auth/useAuth";
import { DeviceReminders } from "../notifications/RemindersControl";
import { ClaimModal } from "./ClaimModal";
import { StrikesSection } from "./StrikesSection";

export interface AccountPageProps {
  showNotice: (msg: string) => void;
}

interface ProfileFormProps {
  user: User;
  showNotice: (msg: string) => void;
}

function AccountProfileForm({ user, showNotice }: ProfileFormProps) {
  const queryClient = useQueryClient();
  const [displayName, setDisplayName] = useState(user.display_name);
  const [phone, setPhone] = useState(user.phone_e164 ?? "");
  const [formError, setFieldError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const isDirty = displayName !== user.display_name || phone !== (user.phone_e164 ?? "");

  useEffect(() => {
    if (!isDirty) return;
    const handleBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
    };
    window.addEventListener("beforeunload", handleBeforeUnload);
    return () => window.removeEventListener("beforeunload", handleBeforeUnload);
  }, [isDirty]);

  const handleSave = async (e: FormEvent) => {
    e.preventDefault();
    const trimmedName = displayName.trim();
    if (trimmedName.length < 1 || trimmedName.length > 80) {
      setFieldError("Name must be 1 to 80 characters.");
      return;
    }
    const trimmedPhone = phone.trim();
    setFieldError(null);
    setSaving(true);
    try {
      const updated = await authApi.updateMe({
        display_name: trimmedName,
        phone_e164: trimmedPhone === "" ? null : trimmedPhone,
      });
      queryClient.setQueryData(ME_QUERY_KEY, updated);
      showNotice("Saved");
    } catch (err) {
      if (err instanceof ApiError) {
        setFieldError(err.message);
      } else {
        setFieldError("Could not save changes.");
      }
    } finally {
      setSaving(false);
    }
  };

  return (
    <form className="stack" noValidate onSubmit={(e) => void handleSave(e)}>
      <div className="field">
        <label className="field__label" htmlFor="account-display-name">
          Name
        </label>
        <input
          id="account-display-name"
          className="field__input"
          value={displayName}
          maxLength={80}
          onChange={(e) => setDisplayName(e.target.value)}
        />
      </div>

      <div className="field">
        <label className="field__label" htmlFor="account-phone">
          Phone number
        </label>
        <input
          id="account-phone"
          className="field__input tabular"
          inputMode="tel"
          value={phone}
          placeholder="+251911234567"
          onChange={(e) => setPhone(e.target.value)}
        />
        <span className="field__hint">
          {user.phone_verified ? "Verified through Telegram" : "Not verified"}
        </span>
      </div>

      {formError ? (
        <p role="alert" className="field__error">
          {formError}
        </p>
      ) : null}

      <div className="cluster">
        <button className="button button--primary" type="submit" disabled={saving || !isDirty} aria-busy={saving || undefined}>
          Save
        </button>
      </div>
    </form>
  );
}

export function AccountPage({ showNotice }: AccountPageProps) {
  const [params] = useSearchParams();
  const queryClient = useQueryClient();
  const { data: user, isLoading } = useMe();
  const memberships = useMemberships(Boolean(user));

  const [confirmUnlinkId, setConfirmUnlinkId] = useState<string | null>(null);
  const [identityError, setIdentityError] = useState<string | null>(null);
  const [regeneratedCodes, setRegeneratedCodes] = useState<string[] | null>(null);
  const [mfaError, setMfaError] = useState<string | null>(null);
  const [busyAction, setBusyAction] = useState(false);
  const [claiming, setClaiming] = useState(false);

  if (!isLoading && !user) {
    return <Navigate to="/sign-in?return_to=%2Faccount" replace />;
  }

  if (isLoading || !user) {
    return (
      <div className="page page--narrow">
        <h1>Account</h1>
        <p className="muted" role="status">
          Loading account...
        </p>
      </div>
    );
  }

  const callbackError = params.get("error");
  const isOwnerOrAdmin =
    user.platform_role === "admin" ||
    user.totp_enrolled ||
    (memberships.data?.some((m) => m.role === "owner") ?? false);

  const handleToggleMarketing = async (checked: boolean) => {
    setBusyAction(true);
    try {
      const updated = await authApi.updateMe({ marketing_opt_in: checked });
      queryClient.setQueryData(ME_QUERY_KEY, updated);
      showNotice("Saved");
    } catch (err) {
      setIdentityError(err instanceof Error ? err.message : "Could not update preference.");
    } finally {
      setBusyAction(false);
    }
  };

  const handleUnlink = async (identityId: string) => {
    setIdentityError(null);
    setBusyAction(true);
    try {
      await authApi.unlinkIdentity(identityId);
      setConfirmUnlinkId(null);
      await queryClient.invalidateQueries({ queryKey: ME_QUERY_KEY });
      showNotice("Unlinked");
    } catch (err) {
      if (err instanceof ApiError && err.code === "LAST_IDENTITY") {
        setIdentityError("You need at least one way to sign in.");
      } else if (err instanceof ApiError) {
        setIdentityError(err.message);
      } else {
        setIdentityError("Could not remove sign-in method.");
      }
      setConfirmUnlinkId(null);
    } finally {
      setBusyAction(false);
    }
  };

  const handleRegenerateCodes = async () => {
    setMfaError(null);
    setBusyAction(true);
    try {
      const res = await authApi.regenerateRecoveryCodes();
      setRegeneratedCodes(res.recovery_codes);
    } catch (err) {
      if (err instanceof ApiError && err.code === "MFA_REQUIRED") {
        return;
      }
      setMfaError(err instanceof Error ? err.message : "Could not generate new recovery codes.");
    } finally {
      setBusyAction(false);
    }
  };

  const providers: Array<{ idp: "telegram" | "google"; label: string }> = [
    { idp: "telegram", label: "Telegram" },
    { idp: "google", label: "Google" },
  ];

  return (
    <div className="page page--narrow">
      <h1>Account</h1>

      {callbackError === "IDENTITY_IN_USE" ? (
        <p role="alert" className="notice notice--warning">
          That Telegram or Google account already belongs to another Schedora account.
        </p>
      ) : null}

      <section className="card" aria-labelledby="profile-heading">
        <h2 id="profile-heading">Profile</h2>
        <AccountProfileForm
          key={`${user.id}:${user.display_name}:${user.phone_e164 ?? ""}:${String(user.phone_verified)}`}
          user={user}
          showNotice={showNotice}
        />
      </section>

      <section className="card" aria-labelledby="linked-heading">
        <h2 id="linked-heading">Linked sign-ins</h2>
        {identityError ? (
          <p role="alert" className="notice notice--danger">
            {identityError}
          </p>
        ) : null}
        <ul className="list">
          {providers.map(({ idp, label }) => {
            const linked = user.identities.find((ident) => ident.idp === idp);
            return (
              <li key={idp} className="list__row">
                <div className="list__main">
                  <strong>{label}</strong>
                  <div className="small muted">
                    {linked ? "Linked" : "Not linked"}
                  </div>
                </div>

                {linked ? (
                  confirmUnlinkId === linked.id ? (
                    <div className="cluster">
                      <button
                        className="button button--danger"
                        type="button"
                        disabled={busyAction}
                        onClick={() => void handleUnlink(linked.id)}
                      >
                        Confirm unlink
                      </button>
                      <button className="button button--quiet" type="button" onClick={() => setConfirmUnlinkId(null)}>
                        Cancel
                      </button>
                    </div>
                  ) : (
                    <button className="button button--secondary" type="button" onClick={() => setConfirmUnlinkId(linked.id)}>
                      Unlink
                    </button>
                  )
                ) : (
                  <a className="button button--secondary" href={`/v1/me/identities/${idp}/link?return_to=${encodeURIComponent("/account")}`}>
                    Link
                  </a>
                )}
              </li>
            );
          })}
        </ul>
      </section>

      <StrikesSection underReview={user.account_status === "under_review"} />

      <section className="card" aria-labelledby="notifications-heading">
        <h2 id="notifications-heading">Notifications</h2>
        <DeviceReminders />
        <label className="check-row">
          <input
            type="checkbox"
            checked={user.marketing_opt_in}
            disabled={busyAction}
            onChange={(e) => void handleToggleMarketing(e.target.checked)}
          />
          Receive updates and offers from businesses I book with
        </label>
      </section>

      {isOwnerOrAdmin ? (
        <section className="card" aria-labelledby="mfa-heading">
          <h2 id="mfa-heading">Two-step verification</h2>
          <p className="muted">{user.totp_enrolled ? "Enabled" : "Not set up"}</p>
          {mfaError ? (
            <p role="alert" className="notice notice--danger">
              {mfaError}
            </p>
          ) : null}
          {user.totp_enrolled ? (
            <button
              className="button button--secondary"
              type="button"
              disabled={busyAction}
              onClick={() => void handleRegenerateCodes()}
            >
              New recovery codes
            </button>
          ) : (
            <Link className="button button--primary" to="/verify/setup?return_to=%2Faccount">Set up two-step verification</Link>
          )}
        </section>
      ) : null}

      <section className="card" aria-labelledby="claim-heading">
        <h2 id="claim-heading">Walk-in bookings</h2>
        <p className="muted">Booked at a front desk before? Add those bookings to your account.</p>
        <button className="button button--secondary" type="button" onClick={() => setClaiming(true)}>
          {messages.claimProfile}
        </button>
      </section>
      {claiming ? <ClaimModal onClose={() => setClaiming(false)} /> : null}

      <section className="card" aria-labelledby="security-links-heading">
        <h2 id="security-links-heading">Security</h2>
        <Link className="button button--secondary" to="/account/devices">
          Signed-in devices
        </Link>
      </section>

      {regeneratedCodes ? (
        <RecoveryCodesModal
          codes={regeneratedCodes}
          regenerated
          showNotice={showNotice}
          onConfirm={() => setRegeneratedCodes(null)}
        />
      ) : null}
    </div>
  );
}
