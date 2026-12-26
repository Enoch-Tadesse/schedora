import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Navigate, useNavigate, useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";

import { Input } from "@/components/ui/input";
import { Notice } from "../../components/Notice";
import { Button } from "../../components/Button";
import { ApiError, authApi, sanitizeReturnTo, type TOTPEnrollData } from "../../lib/api";
import { encodeQrMatrix, qrMatrixToSvgPath } from "./qr";
import { RecoveryCodesModal } from "./RecoveryCodesModal";
import { ME_QUERY_KEY, useMe } from "./useAuth";

export interface TotpSetupPageProps {
  showNotice: (msg: string) => void;
}

export function TotpSetupPage({ showNotice }: TotpSetupPageProps) {
  const [params] = useSearchParams();
  const returnTo = sanitizeReturnTo(params.get("return_to"), "/");
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { data: user, isLoading: userLoading } = useMe();

  const [enrollData, setEnrollData] = useState<TOTPEnrollData | null>(null);
  const [enrollError, setEnrollError] = useState<string | null>(null);
  const [code, setCode] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);

  useEffect(() => {
    if (userLoading || !user || user.totp_enrolled) {
      return;
    }
    let cancelled = false;
    void (async () => {
      try {
        const data = await authApi.enrollTotp();
        if (!cancelled) {
          setEnrollData(data);
        }
      } catch (err) {
        if (cancelled) return;
        if (err instanceof ApiError && err.code === "TOTP_ALREADY_ENROLLED") {
          navigate(`/verify?return_to=${encodeURIComponent(returnTo)}`, { replace: true });
          return;
        }
        setEnrollError(err instanceof Error ? err.message : "Could not start two-step verification setup.");
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [navigate, returnTo, user, userLoading]);

  const qrSvg = useMemo(() => {
    if (!enrollData?.otpauth_uri) return null;
    try {
      const matrix = encodeQrMatrix(enrollData.otpauth_uri);
      return {
        size: matrix.length,
        path: qrMatrixToSvgPath(matrix),
      };
    } catch {
      return null;
    }
  }, [enrollData]);

  if (!userLoading && !user) {
    return <Navigate to={`/sign-in?return_to=${encodeURIComponent(`/verify/setup?return_to=${encodeURIComponent(returnTo)}`)}`} replace />;
  }

  if (!userLoading && user?.totp_enrolled && !recoveryCodes && !enrollData) {
    return <Navigate to={`/verify?return_to=${encodeURIComponent(returnTo)}`} replace />;
  }

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const cleaned = code.trim();
    if (!/^\d{6}$/.test(cleaned)) {
      setFieldError("Enter a 6-digit code.");
      return;
    }
    setFieldError(null);
    setSubmitting(true);
    try {
      const res = await authApi.verifyTotp(cleaned);
      if (res.recovery_codes && res.recovery_codes.length > 0) {
        setRecoveryCodes(res.recovery_codes);
        void queryClient.invalidateQueries({ queryKey: ME_QUERY_KEY });
      } else {
        await queryClient.invalidateQueries({ queryKey: ME_QUERY_KEY });
        navigate(returnTo, { replace: true });
      }
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.code === "TOTP_INVALID") {
          setFieldError("That code didn't work. Check your device's clock and try again.");
        } else if (err.code === "TOTP_ALREADY_ENROLLED") {
          navigate(`/verify?return_to=${encodeURIComponent(returnTo)}`, { replace: true });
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
    <div className="page page--narrow">
      <header className="page__header">
        <h1>Set up two-step verification</h1>
        <p className="page__lede">
        Scan this QR code with your authenticator app, or enter the setup key manually, then enter the 6-digit code.
        </p>
      </header>

      {enrollError ? (
        <Notice tone="danger" role="alert">
          {enrollError}
        </Notice>
      ) : null}

      {enrollData ? (
        <div className="card stack">
          {qrSvg ? (
            <svg
              role="img"
              aria-label="Authenticator QR code"
              width={192}
              height={192}
              viewBox={`-4 -4 ${qrSvg.size + 8} ${qrSvg.size + 8}`}
              style={{ background: "#ffffff", borderRadius: "var(--radius-field)" }}
            >
              <path d={qrSvg.path} fill="#0e1836" />
            </svg>
          ) : null}
          <p className="small">
            Secret key: <code className="tabular" data-testid="totp-secret">{enrollData.secret_base32}</code>
          </p>
        </div>
      ) : !enrollError ? (
        <p className="muted" role="status">
          Loading setup key...
        </p>
      ) : null}

      <form className="stack" noValidate onSubmit={(e) => void handleSubmit(e)}>
        <div className="field">
          <label className="field__label" htmlFor="totp-setup-code">
            6-digit code
          </label>
          <Input
            id="totp-setup-code"
            className="tabular"
            aria-invalid={fieldError ? true : undefined}
            aria-describedby={fieldError ? "totp-setup-error" : undefined}
            inputMode="numeric"
            autoComplete="one-time-code"
            maxLength={6}
            value={code}
            onChange={(e) => setCode(e.target.value)}
          />
          {fieldError ? (
            <p id="totp-setup-error" role="alert" className="field__error">
              {fieldError}
            </p>
          ) : null}
        </div>
        <Button
          block
          type="submit"
          disabled={submitting || !enrollData}
          aria-busy={submitting || undefined}
        >
          Verify
        </Button>
      </form>

      {recoveryCodes ? (
        <RecoveryCodesModal
          codes={recoveryCodes}
          showNotice={showNotice}
          onConfirm={() => {
            setRecoveryCodes(null);
            navigate(returnTo, { replace: true });
          }}
        />
      ) : null}
    </div>
  );
}
