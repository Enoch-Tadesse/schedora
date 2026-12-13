import { useCallback, useEffect, useState } from "react";
import { QueryClient, QueryClientProvider, useQueryClient } from "@tanstack/react-query";
import { BrowserRouter, Link, Route, Routes, useNavigate } from "react-router-dom";

import { AppMenu } from "./components/AppMenu";
import { TopNotice } from "./components/TopNotice";
import { AccountPage } from "./features/account/AccountPage";
import { DevicesPage } from "./features/account/DevicesPage";
import { AuthCallbackPage } from "./features/auth/AuthCallbackPage";
import { SignInPage } from "./features/auth/SignInPage";
import { TotpSetupPage } from "./features/auth/TotpSetupPage";
import { TotpVerifyPage } from "./features/auth/TotpVerifyPage";
import { ME_QUERY_KEY, useMe } from "./features/auth/useAuth";
import { registerAuthHandlers } from "./lib/api";

const queryClient = new QueryClient();

function HomeRoute() {
  const { data: user } = useMe();

  return (
    <main style={{ maxWidth: "48rem", margin: "2rem auto", padding: "0 1rem" }}>
      <h1>Schedora</h1>
      {user ? (
        <p>
          Signed in as <strong>{user.display_name}</strong>.{" "}
          <Link to="/account">Manage account</Link>
        </p>
      ) : (
        <p>
          Book services across Ethiopia. <Link to="/sign-in">Sign in</Link>
        </p>
      )}
    </main>
  );
}

export function AppRoutes() {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [notice, setNotice] = useState<string | null>(null);
  const [sessionRevoked, setSessionRevoked] = useState(false);

  const showNotice = useCallback((msg: string) => {
    setNotice(msg);
  }, []);

  const dismissNotice = useCallback(() => {
    setNotice(null);
  }, []);

  useEffect(() => {
    return registerAuthHandlers({
      onSessionRevoked: () => {
        setSessionRevoked(true);
        navigate("/sign-in?notice=session_revoked", { replace: true });
        queueMicrotask(() => {
          qc.setQueryData(ME_QUERY_KEY, null);
        });
      },
      onUnauthenticated: (returnTo: string) => {
        navigate(`/sign-in?return_to=${encodeURIComponent(returnTo)}`, { replace: true });
        queueMicrotask(() => {
          qc.setQueryData(ME_QUERY_KEY, null);
        });
      },
      onMFARequired: (enrolled: boolean, returnTo: string) => {
        const base = enrolled ? "/verify" : "/verify/setup";
        navigate(`${base}?return_to=${encodeURIComponent(returnTo)}`);
      },
    });
  }, [navigate, qc]);

  return (
    <>
      <TopNotice message={notice} onDismiss={dismissNotice} />
      <AppMenu showNotice={showNotice} />
      <Routes>
        <Route path="/" element={<HomeRoute />} />
        <Route
          path="/sign-in"
          element={
            <SignInPage
              sessionRevoked={sessionRevoked}
              onClearSessionRevoked={() => setSessionRevoked(false)}
            />
          }
        />
        <Route path="/auth/callback" element={<AuthCallbackPage showNotice={showNotice} />} />
        <Route path="/verify/setup" element={<TotpSetupPage showNotice={showNotice} />} />
        <Route path="/verify" element={<TotpVerifyPage showNotice={showNotice} />} />
        <Route path="/account" element={<AccountPage showNotice={showNotice} />} />
        <Route path="/account/devices" element={<DevicesPage showNotice={showNotice} />} />
        <Route path="*" element={<HomeRoute />} />
      </Routes>
    </>
  );
}

export function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <AppRoutes />
      </BrowserRouter>
    </QueryClientProvider>
  );
}
