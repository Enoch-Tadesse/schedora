import { useEffect } from "react";
import { Navigate, useSearchParams } from "react-router-dom";

import { sanitizeReturnTo } from "../../lib/api";
import { useMe } from "./useAuth";

export interface SignInPageProps {
  sessionRevoked?: boolean;
  onClearSessionRevoked?: () => void;
}

export function SignInPage({ sessionRevoked = false, onClearSessionRevoked }: SignInPageProps) {
  const [params] = useSearchParams();
  const returnTo = sanitizeReturnTo(params.get("return_to"), "/");
  const showRevokedNotice = sessionRevoked || params.get("notice") === "session_revoked";
  const { data: user, isLoading } = useMe();

  useEffect(() => {
    if (!isLoading && user && onClearSessionRevoked) {
      onClearSessionRevoked();
    }
  }, [isLoading, onClearSessionRevoked, user]);

  if (!isLoading && user) {
    return <Navigate to={returnTo} replace />;
  }

  const encodedReturn = encodeURIComponent(returnTo);

  return (
    <main style={{ maxWidth: "32rem", margin: "2rem auto", padding: "0 1rem" }}>
      <h1>Sign in</h1>

      {showRevokedNotice ? (
        <p role="alert">You were signed out. Sign in again.</p>
      ) : null}

      <p>Continue with your Telegram or Google account to sign in to Schedora.</p>

      <div style={{ display: "grid", gap: "0.75rem", margin: "1.25rem 0" }}>
        <a href={`/v1/auth/telegram/start?return_to=${encodedReturn}`}>
          Continue with Telegram
        </a>
        <p style={{ margin: 0, fontSize: "0.875rem" }}>
          Signing in with Telegram also verifies your phone number.
        </p>

        <a href={`/v1/auth/google/start?return_to=${encodedReturn}`}>
          Continue with Google
        </a>
      </div>

      <p style={{ fontSize: "0.875rem" }}>
        Can't use Telegram or Google? Ask the business to book you by phone.
      </p>
    </main>
  );
}
