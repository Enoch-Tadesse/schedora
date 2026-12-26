import { useEffect } from "react";
import { Navigate, useSearchParams } from "react-router-dom";

import { Mark } from "../../components/Mark";
import { Notice } from "../../components/Notice";
import { ButtonAnchor } from "../../components/Button";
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
    <div className="mx-auto grid w-full max-w-md gap-6 rounded-2xl sm:border sm:bg-card sm:p-10 lg:my-10">
      <header className="page__header">
        <Mark className="mb-3 h-16 justify-self-start" />
        <h1>Sign in</h1>
        <p className="page__lede">Continue with your Telegram or Google account to sign in to Schedora.</p>
      </header>

      {showRevokedNotice ? (
        <Notice tone="warning" role="alert">
          You were signed out. Sign in again.
        </Notice>
      ) : null}

      <div className="stack">
        <ButtonAnchor variant="primary" block href={`/v1/auth/telegram/start?return_to=${encodedReturn}`}>
          Continue with Telegram
        </ButtonAnchor>
        <p className="small muted">
          Signing in with Telegram also verifies your phone number.
        </p>

        <ButtonAnchor block href={`/v1/auth/google/start?return_to=${encodedReturn}`}>
          Continue with Google
        </ButtonAnchor>
      </div>

      <p className="small muted">
        Can't use Telegram or Google? Ask the business to book you by phone.
      </p>
    </div>
  );
}
