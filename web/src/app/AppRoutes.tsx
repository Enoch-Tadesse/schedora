import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Navigate, Outlet, Route, Routes, useLocation, useNavigate } from "react-router-dom";

import { QueryView } from "../components/QueryView";
import { Skeleton } from "../components/Skeleton";
import { NotFoundPage, PlannedScreen } from "../components/StatusPages";
import { AccountPage } from "../features/account/AccountPage";
import { DevicesPage } from "../features/account/DevicesPage";
import { AuthCallbackPage } from "../features/auth/AuthCallbackPage";
import { SignInPage } from "../features/auth/SignInPage";
import { TotpSetupPage } from "../features/auth/TotpSetupPage";
import { TotpVerifyPage } from "../features/auth/TotpVerifyPage";
import { ME_QUERY_KEY, useMe, useMemberships } from "../features/auth/useAuth";
import { HomePage } from "../features/home/HomePage";
import { registerAuthHandlers } from "../lib/api";
import { AppShell } from "./AppShell";
import { areaForPath, areaHome } from "./areas";
import { useTopMessage } from "./contexts";

function signInPath(location: { pathname: string; search: string }): string {
  return `/sign-in?return_to=${encodeURIComponent(location.pathname + location.search)}`;
}

/**
 * Provider area guard (placeholder until S04): signed in with at least one live
 * membership. Anyone else gets GLB-06, never a "forbidden" page (NFR-019).
 * Owner two-step verification is enforced by the API (401 MFA_REQUIRED).
 */
function RequireProvider() {
  const location = useLocation();
  const me = useMe();
  const memberships = useMemberships(Boolean(me.data));
  if (me.isPending) {
    return <Skeleton />;
  }
  if (!me.data) {
    return <Navigate to={signInPath(location)} replace />;
  }
  // A failed membership read is GLB-07 or GLB-03, never a misleading GLB-06.
  return (
    <QueryView query={memberships} home={areaHome.customer}>
      {(items) => (items.length === 0 ? <NotFoundPage home={areaHome.customer} /> : <Outlet />)}
    </QueryView>
  );
}

/** Admin area guard (placeholder until S17): platform admins only; others get GLB-06. */
function RequireAdmin() {
  const location = useLocation();
  const me = useMe();
  if (me.isPending) {
    return <Skeleton />;
  }
  if (!me.data) {
    return <Navigate to={signInPath(location)} replace />;
  }
  if (me.data.platform_role !== "admin") {
    return <NotFoundPage home={areaHome.customer} />;
  }
  return <Outlet />;
}

function AreaNotFound() {
  const location = useLocation();
  return <NotFoundPage home={areaHome[areaForPath(location.pathname)]} />;
}

/** Addresses from the UFS screen specs that later stages build. */
const plannedCustomer: Array<[string, string]> = [
  ["/search", "Search results"],
  ["/p/:slug", "Provider page"],
  ["/p/:slug/reviews", "Provider reviews"],
  ["/bookings", "My bookings"],
  ["/bookings/:bookingId", "Booking detail"],
  ["/bookings/:bookingId/created", "Booking created"],
  ["/bookings/:bookingId/reschedule", "Reschedule"],
  ["/bookings/:bookingId/deposit", "Pay deposit"],
  ["/bookings/:bookingId/dispute", "Dispute"],
  ["/bookings/:bookingId/report", "Report a problem with this appointment"],
  ["/bookings/:bookingId/review", "Review"],
  ["/inbox", "Inbox"],
  ["/family", "Family"],
  ["/invites/guardian/:token", "Accept guardian invite"],
  ["/invites/member/:token", "Accept member invite"],
  ["/m/:token", "Manage booking"],
  ["/m/:token/reschedule", "Reschedule"],
  ["/business/new", "Register your business"],
];

const plannedProvider: Array<[string, string]> = [
  ["application", "Application"],
  ["setup", "Setup checklist"],
  ["calendar", "Calendar"],
  ["requests", "Requests"],
  ["schedules", "Schedules"],
  ["schedules/review", "Review changes"],
  ["services", "Services"],
  ["services/:serviceId", "Service editor"],
  ["policies", "Policies"],
  ["team", "Team"],
  ["team/staff/:staffId", "Staff detail"],
  ["ledger", "Ledger"],
  ["insights", "Insights"],
  ["reviews", "Reviews"],
  ["notifications/failed", "Failed notifications"],
  ["settings", "Business settings"],
  ["link", "Booking link and QR"],
  ["activity", "Activity log"],
];

const plannedAdmin: Array<[string, string]> = [
  ["applications/:id", "Application review"],
  ["disputes/:id", "Dispute case"],
  ["reports/:id", "Provider-failure report case"],
  ["refunds/:id", "Refund escalation case"],
  ["accounts/:id", "Account review case"],
  ["flags/:id", "Review flag case"],
  ["appeals/:id", "Review appeal case"],
  ["bookings/:id", "Booking timeline"],
  ["providers/:id", "Provider"],
  ["incidents", "Incidents"],
  ["limits", "Platform limits"],
  ["holidays", "Public holidays"],
  ["audit", "Audit log"],
  ["notifications", "Notification failures"],
];

export function AppRoutes() {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const [sessionRevoked, setSessionRevoked] = useState(false);

  useEffect(() => {
    return registerAuthHandlers({
      onSessionRevoked: () => {
        setSessionRevoked(true);
        navigate("/sign-in?notice=session_revoked", { replace: true });
        queueMicrotask(() => {
          queryClient.setQueryData(ME_QUERY_KEY, null);
        });
      },
      onUnauthenticated: (returnTo: string) => {
        navigate(`/sign-in?return_to=${encodeURIComponent(returnTo)}`, { replace: true });
        queueMicrotask(() => {
          queryClient.setQueryData(ME_QUERY_KEY, null);
        });
      },
      onMFARequired: (enrolled: boolean, returnTo: string) => {
        const base = enrolled ? "/verify" : "/verify/setup";
        navigate(`${base}?return_to=${encodeURIComponent(returnTo)}`);
      },
    });
  }, [navigate, queryClient]);

  return (
    <Routes>
      <Route element={<AppShell />}>
        <Route index element={<HomePage />} />
        <Route
          path="sign-in"
          element={
            <SignInPage sessionRevoked={sessionRevoked} onClearSessionRevoked={() => setSessionRevoked(false)} />
          }
        />
        <Route path="auth/callback" element={<AuthCallbackPage showNotice={showMessage} />} />
        <Route path="verify/setup" element={<TotpSetupPage showNotice={showMessage} />} />
        <Route path="verify" element={<TotpVerifyPage showNotice={showMessage} />} />
        <Route path="account" element={<AccountPage showNotice={showMessage} />} />
        <Route path="account/devices" element={<DevicesPage showNotice={showMessage} />} />
        {plannedCustomer.map(([path, name]) => (
          <Route key={path} path={path} element={<PlannedScreen name={name} />} />
        ))}

        <Route path="business" element={<RequireProvider />}>
          <Route index element={<Navigate to="calendar" replace />} />
          {plannedProvider.map(([path, name]) => (
            <Route key={path} path={path} element={<PlannedScreen name={name} />} />
          ))}
          <Route path="*" element={<AreaNotFound />} />
        </Route>

        <Route path="admin" element={<RequireAdmin />}>
          <Route index element={<PlannedScreen name="Queues" />} />
          {plannedAdmin.map(([path, name]) => (
            <Route key={path} path={path} element={<PlannedScreen name={name} />} />
          ))}
          <Route path="*" element={<AreaNotFound />} />
        </Route>

        <Route path="*" element={<AreaNotFound />} />
      </Route>
    </Routes>
  );
}
