import { useEffect, useState, type FormEvent } from "react";
import { Link, Navigate, useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";

import { ApiError, authApi, type User } from "../../lib/api";
import { RecoveryCodesModal } from "../auth/RecoveryCodesModal";
import { ME_QUERY_KEY, useMe, useMemberships } from "../auth/useAuth";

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
    <form onSubmit={(e) => void handleSave(e)} style={{ display: "grid", gap: "0.75rem" }}>
      <div style={{ display: "grid", gap: "0.25rem" }}>
        <label htmlFor="account-display-name">Name</label>
        <input
          id="account-display-name"
          value={displayName}
          maxLength={80}
          onChange={(e) => setDisplayName(e.target.value)}
        />
      </div>

      <div style={{ display: "grid", gap: "0.25rem" }}>
        <label htmlFor="account-phone">Phone number</label>
        <input
          id="account-phone"
          value={phone}
          placeholder="+251911234567"
          onChange={(e) => setPhone(e.target.value)}
        />
        <span style={{ fontSize: "0.875rem" }}>
          {user.phone_verified ? "Verified through Telegram" : "Not verified"}
        </span>
      </div>

      {formError ? <p role="alert">{formError}</p> : null}

      <div>
        <button type="submit" disabled={saving || !isDirty}>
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

  if (!isLoading && !user) {
    return <Navigate to="/sign-in?return_to=%2Faccount" replace />;
  }

  if (isLoading || !user) {
    return (
      <main style={{ maxWidth: "36rem", margin: "2rem auto", padding: "0 1rem" }}>
        <h1>Account</h1>
        <p>Loading account...</p>
      </main>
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
    <main style={{ maxWidth: "36rem", margin: "2rem auto", padding: "0 1rem", display: "grid", gap: "1.5rem" }}>
      <h1>Account</h1>

      {callbackError === "IDENTITY_IN_USE" ? (
        <p role="alert">That Telegram or Google account already belongs to another Schedora account.</p>
      ) : null}

      <section aria-labelledby="profile-heading">
        <h2 id="profile-heading">Profile</h2>
        <AccountProfileForm
          key={`${user.id}:${user.display_name}:${user.phone_e164 ?? ""}:${String(user.phone_verified)}`}
          user={user}
          showNotice={showNotice}
        />
      </section>

      <section aria-labelledby="linked-heading">
        <h2 id="linked-heading">Linked sign-ins</h2>
        {identityError ? <p role="alert">{identityError}</p> : null}
        <ul style={{ listStyle: "none", padding: 0, display: "grid", gap: "0.75rem" }}>
          {providers.map(({ idp, label }) => {
            const linked = user.identities.find((ident) => ident.idp === idp);
            return (
              <li
                key={idp}
                style={{
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                  gap: "0.5rem",
                  border: "1px solid #e5e7eb",
                  padding: "0.75rem",
                  borderRadius: "0.375rem",
                }}
              >
                <div>
                  <strong>{label}</strong>
                  <div style={{ fontSize: "0.875rem" }}>
                    {linked ? "Linked" : "Not linked"}
                  </div>
                </div>

                {linked ? (
                  confirmUnlinkId === linked.id ? (
                    <div style={{ display: "flex", gap: "0.5rem" }}>
                      <button
                        type="button"
                        disabled={busyAction}
                        onClick={() => void handleUnlink(linked.id)}
                      >
                        Confirm unlink
                      </button>
                      <button type="button" onClick={() => setConfirmUnlinkId(null)}>
                        Cancel
                      </button>
                    </div>
                  ) : (
                    <button type="button" onClick={() => setConfirmUnlinkId(linked.id)}>
                      Unlink
                    </button>
                  )
                ) : (
                  <a href={`/v1/me/identities/${idp}/link?return_to=${encodeURIComponent("/account")}`}>
                    Link
                  </a>
                )}
              </li>
            );
          })}
        </ul>
      </section>

      <section aria-labelledby="notifications-heading">
        <h2 id="notifications-heading">Notifications</h2>
        <label style={{ display: "flex", alignItems: "center", gap: "0.5rem" }}>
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
        <section aria-labelledby="mfa-heading">
          <h2 id="mfa-heading">Two-step verification</h2>
          <p>{user.totp_enrolled ? "Enabled" : "Not set up"}</p>
          {mfaError ? <p role="alert">{mfaError}</p> : null}
          {user.totp_enrolled ? (
            <button
              type="button"
              disabled={busyAction}
              onClick={() => void handleRegenerateCodes()}
            >
              New recovery codes
            </button>
          ) : (
            <Link to="/verify/setup?return_to=%2Faccount">Set up two-step verification</Link>
          )}
        </section>
      ) : null}

      <section aria-labelledby="security-links-heading">
        <h2 id="security-links-heading">Security</h2>
        <Link to="/account/devices">Signed-in devices</Link>
      </section>

      {regeneratedCodes ? (
        <RecoveryCodesModal
          codes={regeneratedCodes}
          regenerated
          showNotice={showNotice}
          onConfirm={() => setRegeneratedCodes(null)}
        />
      ) : null}
    </main>
  );
}
