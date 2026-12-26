import { useEffect } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";

import { Notice } from "../../components/Notice";
import { ButtonLink } from "../../components/Button";
import { sanitizeReturnTo } from "../../lib/api";
import { ME_QUERY_KEY } from "./useAuth";

export interface AuthCallbackPageProps {
  showNotice: (msg: string) => void;
}

const ERROR_MESSAGES: Record<string, string> = {
  cancelled: "Sign-in was cancelled.",
  OAUTH_STATE_INVALID: "Sign-in expired. Try again.",
  ACCOUNT_UNDER_REVIEW: "This account is temporarily under review.",
};

export function AuthCallbackPage({ showNotice }: AuthCallbackPageProps) {
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  const errorCode = params.get("error");
  const mode = params.get("mode");
  const returnTo = sanitizeReturnTo(params.get("return_to"), mode === "link" ? "/account" : "/");

  useEffect(() => {
    if (errorCode === "IDENTITY_IN_USE") {
      showNotice("That Telegram or Google account already belongs to another Schedora account.");
      navigate("/account?error=IDENTITY_IN_USE", { replace: true });
      return;
    }
    if (errorCode) {
      return;
    }
    void queryClient.invalidateQueries({ queryKey: ME_QUERY_KEY });
    if (mode === "link") {
      showNotice("Linked");
    }
    navigate(returnTo, { replace: true });
  }, [errorCode, mode, navigate, queryClient, returnTo, showNotice]);

  if (errorCode && errorCode !== "IDENTITY_IN_USE") {
    const message = ERROR_MESSAGES[errorCode] ?? "Could not finish sign-in. Try again.";
    return (
      <div className="page page--narrow">
        <h1>Signing in</h1>
        <Notice tone="danger" role="alert">
          {message}
        </Notice>
        <div className="cluster">
          <ButtonLink to="/sign-in">
            Try again
          </ButtonLink>
        </div>
      </div>
    );
  }

  return (
    <div className="page page--narrow">
      <h1>Signing in</h1>
      <p className="muted" role="status">
        Completing sign-in...
      </p>
    </div>
  );
}
