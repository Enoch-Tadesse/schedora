import { useState, type FormEvent } from "react";
import { Link, Navigate, useNavigate, useSearchParams } from "react-router-dom";

import { Input } from "@/components/ui/input";
import { Button } from "../../components/Button";
import { Mark } from "../../components/Mark";
import { ApiError, authApi, sanitizeReturnTo } from "../../lib/api";
import { useMe } from "./useAuth";

export interface TotpVerifyPageProps {
  showNotice: (msg: string) => void;
}

export function TotpVerifyPage({ showNotice }: TotpVerifyPageProps) {
  const [params] = useSearchParams();
  const returnTo = sanitizeReturnTo(params.get("return_to"), "/");
  const navigate = useNavigate();
  const { data: user, isLoading: userLoading } = useMe();

  const [recoveryMode, setRecoveryMode] = useState(false);
  const [value, setValue] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  if (!userLoading && !user) {
    return <Navigate to={`/sign-in?return_to=${encodeURIComponent(`/verify?return_to=${encodeURIComponent(returnTo)}`)}`} replace />;
  }

  if (!userLoading && user && !user.totp_enrolled) {
    return <Navigate to={`/verify/setup?return_to=${encodeURIComponent(returnTo)}`} replace />;
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const cleaned = value.trim();
    if (!recoveryMode && !/^\d{6}$/.test(cleaned)) {
      setFieldError("Enter a 6-digit code.");
      return;
    }
    const normalizedRecovery = cleaned.replace(/[^0-9A-Za-z]/g, "");
    if (recoveryMode && normalizedRecovery.length !== 10) {
      setFieldError("Enter a 10-character recovery code.");
      return;
    }

    setFieldError(null);
    setSubmitting(true);
    try {
      if (recoveryMode) {
        const res = await authApi.recoverTotp(normalizedRecovery);
        if (res.remaining_codes === 0) {
          showNotice("Recovery code used. 0 left. Generate new codes in Account.");
        } else {
          showNotice(`Recovery code used. ${res.remaining_codes} left.`);
        }
        navigate(returnTo, { replace: true });
      } else {
        await authApi.verifyTotp(cleaned);
        navigate(returnTo, { replace: true });
      }
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.code === "TOTP_INVALID") {
          setFieldError(
            recoveryMode
              ? "That recovery code didn't work."
              : "That code didn't work. Check your device's clock and try again.",
          );
        } else {
          setFieldError(err.message);
        }
      } else {
        setFieldError("Could not verify code.");
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="mx-auto grid w-full max-w-md gap-6 rounded-2xl sm:border sm:bg-card sm:p-10 lg:my-10">
      <header className="page__header">
        <Mark className="mb-3 h-16 justify-self-start" />
        <h1>Enter verification code</h1>
      </header>

      <form className="stack" noValidate onSubmit={(e) => void handleSubmit(e)}>
        <div className="field">
          <label className="field__label" htmlFor="totp-verify-input">
            {recoveryMode ? "10-character recovery code" : "6-digit code"}
          </label>
          <Input
            id="totp-verify-input"
            className="tabular"
            aria-invalid={fieldError ? true : undefined}
            aria-describedby={fieldError ? "totp-verify-error" : undefined}
            inputMode={recoveryMode ? "text" : "numeric"}
            autoComplete="one-time-code"
            value={value}
            onChange={(e) => setValue(e.target.value)}
          />
          {fieldError ? (
            <p id="totp-verify-error" role="alert" className="field__error">
              {fieldError}
            </p>
          ) : null}
        </div>
        <Button block type="submit" disabled={submitting} aria-busy={submitting || undefined}>
          Verify
        </Button>
      </form>

      <div className="stack">
        <Button
          variant="quiet"
          onClick={() => {
            setRecoveryMode((m) => !m);
            setValue("");
            setFieldError(null);
          }}
        >
          {recoveryMode ? "Use an authenticator code" : "Use a recovery code"}
        </Button>

        <p className="small muted">
          Lost your device? Ask a Schedora admin to reset two-step verification.
        </p>

        <Link to="/">Back to home</Link>
      </div>
    </div>
  );
}
