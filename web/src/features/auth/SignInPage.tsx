import { useCallback, useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Navigate, useSearchParams } from "react-router-dom";

import { Mark } from "../../components/Mark";
import { Notice } from "../../components/Notice";
import { ButtonAnchor } from "../../components/Button";
import { sanitizeReturnTo, type DemoAccount } from "../../lib/api";
import { DemoAccounts } from "./DemoAccounts";
import { GoogleLogo, TelegramLogo } from "./ProviderLogos";
import { ME_QUERY_KEY, useMe } from "./useAuth";

export interface SignInPageProps {
  sessionRevoked?: boolean;
  onClearSessionRevoked?: () => void;
}

export function SignInPage({ sessionRevoked = false, onClearSessionRevoked }: SignInPageProps) {
  const [params] = useSearchParams();
  const returnTo = sanitizeReturnTo(params.get("return_to"), "/");
  const showRevokedNotice = sessionRevoked || params.get("notice") === "session_revoked";
  const { data: user, isLoading } = useMe();
  const queryClient = useQueryClient();
  const [home, setHome] = useState("/");
  // Someone sent here from a page goes back to it; anyone else starts in the
  // part of the app that the demo account is about.
  const enterDemo = useCallback(
    async (account: DemoAccount) => {
      setHome(account.home_path);
      await queryClient.invalidateQueries({ queryKey: ME_QUERY_KEY });
    },
    [queryClient],
  );

  useEffect(() => {
    if (!isLoading && user && onClearSessionRevoked) {
      onClearSessionRevoked();
    }
  }, [isLoading, onClearSessionRevoked, user]);

  if (!isLoading && user) {
    return <Navigate to={returnTo === "/" ? home : returnTo} replace />;
  }

  const encodedReturn = encodeURIComponent(returnTo);

  return (
    <div className="mx-auto grid w-full max-w-lg gap-6 rounded-2xl sm:border sm:bg-card sm:p-10 lg:my-10">
      <header className="page__header">
        <Mark className="mb-3 h-16 justify-self-start" />
        <h1>Sign in</h1>
        <p className="page__lede">Use your Telegram or Google account.</p>
      </header>

      {showRevokedNotice ? (
        <Notice tone="warning" role="alert">
          You were signed out. Sign in again.
        </Notice>
      ) : null}

      <div className="grid gap-3">
        <ButtonAnchor block className="h-12 gap-3" href={`/v1/auth/telegram/start?return_to=${encodedReturn}`}>
          <TelegramLogo className="size-5" />
          Continue with Telegram
        </ButtonAnchor>
        <ButtonAnchor block className="h-12 gap-3" href={`/v1/auth/google/start?return_to=${encodedReturn}`}>
          <GoogleLogo className="size-5" />
          Continue with Google
        </ButtonAnchor>
      </div>

      <DemoAccounts onSignedIn={enterDemo} />

      <p className="small muted">
        Can't use Telegram or Google? Ask the business to book you by phone.
      </p>
    </div>
  );
}
