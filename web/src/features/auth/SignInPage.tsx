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
    <div className="page page--narrow">
      <header className="page__header">
        <h1>Sign in</h1>
        <p className="page__lede">Continue with your Telegram or Google account to sign in to Schedora.</p>
      </header>

      {showRevokedNotice ? (
        <p role="alert" className="notice notice--warning">
          You were signed out. Sign in again.
        </p>
      ) : null}

      <div className="stack">
        <a className="button button--primary button--block" href={`/v1/auth/telegram/start?return_to=${encodedReturn}`}>
          Continue with Telegram
        </a>
        <p className="small muted">
          Signing in with Telegram also verifies your phone number.
        </p>

        <a className="button button--secondary button--block" href={`/v1/auth/google/start?return_to=${encodedReturn}`}>
          Continue with Google
        </a>
      </div>

      <p className="small muted">
        Can't use Telegram or Google? Ask the business to book you by phone.
      </p>
    </div>
  );
}
