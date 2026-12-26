import { Suspense, useEffect, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Navigate, Outlet, Route, Routes, useLocation, useNavigate, useOutletContext, useSearchParams } from "react-router-dom";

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
import BookingDetailPage from "../features/booking/BookingDetailPage";
import BookingFlowPage from "../features/booking/BookingFlowPage";
import BookingResultPage from "../features/booking/BookingResultPage";
import DisputePage from "../features/booking/DisputePage";
import ManageBookingPage from "../features/booking/ManageBookingPage";
import ManageReschedulePage from "../features/booking/ManageReschedulePage";
import MyBookingsPage from "../features/booking/MyBookingsPage";
import ProviderPage from "../features/booking/ProviderPage";
import ReportPage from "../features/booking/ReportPage";
import ReschedulePage from "../features/booking/ReschedulePage";
import ReviewsDrawer from "../features/booking/ReviewsDrawer";
import UnknownBookingPage from "../features/booking/UnknownBookingPage";
import { HomePage } from "../features/home/HomePage";
import InboxPage from "../features/notifications/InboxPage";
import type { BusinessOutlet } from "../features/provider/business";
import SearchPage from "../features/search/SearchPage";
import { registerAuthHandlers } from "../lib/api";
import { forgetCalendars, pruneCalendars } from "../lib/offlineCalendar";
import { forgetDevice } from "../lib/push";
import { AppShell } from "./AppShell";
import { areaForPath, areaHome } from "./areas";
import { useConnectivity, useTopMessage } from "./contexts";
import { lazyPage } from "./lazyPage";

// The business area is a bundle of its own, so customers do not download it.
const AcceptInvitePage = lazyPage(() => import("../features/provider/AcceptInvitePage"));
const ApplicationPage = lazyPage(() => import("../features/provider/ApplicationPage"));
const BookingLinkPage = lazyPage(() => import("../features/provider/BookingLinkPage"));
const BusinessSettingsPage = lazyPage(() => import("../features/provider/BusinessSettingsPage"));
const CalendarPage = lazyPage(() => import("../features/provider/CalendarPage"));
const FailedNotificationsPage = lazyPage(() => import("../features/provider/FailedNotificationsPage"));
const OfflineCalendar = lazyPage(async () => ({ default: (await import("../features/provider/OfflineCalendar")).OfflineCalendar }));
const PoliciesPage = lazyPage(() => import("../features/provider/PoliciesPage"));
const RegisterBusinessPage = lazyPage(() => import("../features/provider/RegisterBusinessPage"));
const RequestsPage = lazyPage(() => import("../features/provider/RequestsPage"));
const ServiceEditorPage = lazyPage(() => import("../features/provider/ServiceEditorPage"));
const ServicesPage = lazyPage(() => import("../features/provider/ServicesPage"));
const SetupPage = lazyPage(() => import("../features/provider/SetupPage"));
const StaffDetailPage = lazyPage(() => import("../features/provider/StaffDetailPage"));
const TeamPage = lazyPage(() => import("../features/provider/TeamPage"));
const ReviewChangesPage = lazyPage(() => import("../features/schedules/ReviewChangesPage"));
const SchedulesPage = lazyPage(() => import("../features/schedules/SchedulesPage"));

// So is the admin area.
const ApplicationReviewPage = lazyPage(() => import("../features/admin/ApplicationReviewPage"));
const DisputeCasePage = lazyPage(async () => ({ default: (await import("../features/admin/CasePage")).DisputeCasePage }));
const ProviderAdminPage = lazyPage(() => import("../features/admin/ProviderAdminPage"));
const QueuesPage = lazyPage(() => import("../features/admin/QueuesPage"));
const ReportCasePage = lazyPage(async () => ({ default: (await import("../features/admin/CasePage")).ReportCasePage }));

function signInPath(location: { pathname: string; search: string }): string {
  return `/sign-in?return_to=${encodeURIComponent(location.pathname + location.search)}`;
}

/** Notifications name their business in the address: switch to it, or GLB-06 for one the person has left. */
function LinkedBusiness({ businesses, children }: { businesses: string[]; children: ReactNode }) {
  const [params, setParams] = useSearchParams();
  const outlet = useOutletContext<BusinessOutlet | undefined>();
  const linked = params.get("business");
  const known = linked !== null && businesses.includes(linked);
  const select = outlet?.selectBusiness;
  useEffect(() => {
    if (linked && known) {
      select?.(linked);
      setParams(
        (current) => {
          const next = new URLSearchParams(current);
          next.delete("business");
          return next;
        },
        { replace: true },
      );
    }
  }, [linked, known, select, setParams]);
  if (linked !== null) {
    return known ? <Skeleton /> : <NotFoundPage home={areaHome.customer} />;
  }
  return children;
}

/**
 * Provider area guard: signed in with at least one live
 * membership. Anyone else gets GLB-06, never a "forbidden" page (NFR-019).
 * Owner two-step verification is enforced by the API (401 MFA_REQUIRED).
 */
function RequireProvider() {
  const location = useLocation();
  const outlet = useOutletContext();
  const me = useMe();
  const memberships = useMemberships(Boolean(me.data));
  const { online } = useConnectivity();
  const userId = me.data?.id;
  useEffect(() => {
    if (userId && memberships.data) {
      void pruneCalendars(userId, memberships.data.map((m) => m.provider.id), Date.now());
    }
  }, [userId, memberships.data]);
  // Opened without a connection: nobody can be asked who this is, but the
  // calendar saved on this device ends with its session, so it may show.
  if (!online && me.data !== null && !memberships.data) {
    return location.pathname === areaHome.provider ? (
      <Suspense fallback={<Skeleton />}>
        <OfflineCalendar />
      </Suspense>
    ) : null;
  }
  if (me.isPending) {
    return <Skeleton />;
  }
  if (!me.data) {
    return <Navigate to={signInPath(location)} replace />;
  }
  // A failed membership read is GLB-07 or GLB-03, never a misleading GLB-06.
  return (
    <QueryView query={memberships} home={areaHome.customer}>
      {(items) =>
        items.length === 0 ? (
          <NotFoundPage home={areaHome.customer} />
        ) : (
          <LinkedBusiness businesses={items.map((m) => m.provider.id)}>
            <Suspense fallback={<Skeleton />}>
              <Outlet context={outlet} />
            </Suspense>
          </LinkedBusiness>
        )
      }
    </QueryView>
  );
}

/** Admin area guard: platform admins only; others get GLB-06. */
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
  return (
    <Suspense fallback={<Skeleton />}>
      <Outlet />
    </Suspense>
  );
}

function AreaNotFound() {
  const location = useLocation();
  return <NotFoundPage home={areaHome[areaForPath(location.pathname)]} />;
}

/** Addresses from the UFS screen specs that later stages build. */
const plannedCustomer: Array<[string, string]> = [
  ["/bookings/:bookingId/deposit", "Pay deposit"],
  ["/bookings/:bookingId/review", "Review"],
  ["/family", "Family"],
  ["/invites/guardian/:token", "Accept guardian invite"],
];

const plannedProvider: Array<[string, string]> = [
  ["ledger", "Ledger"],
  ["insights", "Insights"],
  ["reviews", "Reviews"],
  ["activity", "Activity log"],
];

const plannedAdmin: Array<[string, string]> = [
  ["refunds/:id", "Refund escalation case"],
  ["accounts/:id", "Account review case"],
  ["flags/:id", "Review flag case"],
  ["appeals/:id", "Review appeal case"],
  ["bookings/:id", "Booking timeline"],
  ["incidents", "Incidents"],
  ["limits", "Platform limits"],
  ["holidays", "Public holidays"],
  ["audit", "Audit log"],
  ["notifications", "Notification failures"],
];

/** The calendar kept for offline use ends with the session, and is never another account's. */
function useCalendarOwner() {
  const me = useMe();
  const signedOut = me.data === null;
  const userId = me.data?.id;
  useEffect(() => {
    if (signedOut) {
      void forgetCalendars();
    } else if (userId) {
      void pruneCalendars(userId, null, Date.now());
    }
  }, [signedOut, userId]);
}

export function AppRoutes() {
  useCalendarOwner();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const [sessionRevoked, setSessionRevoked] = useState(false);

  useEffect(() => {
    return registerAuthHandlers({
      onSessionRevoked: () => {
        setSessionRevoked(true);
        void forgetDevice().catch(() => undefined);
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
        <Route path="business/new" element={<Suspense fallback={<Skeleton />}><RegisterBusinessPage /></Suspense>} />
        <Route path="invites/member/:token" element={<Suspense fallback={<Skeleton />}><AcceptInvitePage /></Suspense>} />
        <Route path="search" element={<SearchPage />} />
        <Route path="p/:slug" element={<ProviderPage />}>
          <Route path="reviews" element={<ReviewsDrawer />} />
        </Route>
        <Route path="p/:slug/book" element={<BookingFlowPage />} />
        <Route path="book/unknown" element={<UnknownBookingPage />} />
        <Route path="bookings" element={<MyBookingsPage />} />
        <Route path="bookings/:bookingId" element={<BookingDetailPage />} />
        <Route path="bookings/:bookingId/created" element={<BookingResultPage />} />
        <Route path="bookings/:bookingId/reschedule" element={<ReschedulePage />} />
        <Route path="bookings/:bookingId/dispute" element={<DisputePage />} />
        <Route path="bookings/:bookingId/report" element={<ReportPage />} />
        <Route path="inbox" element={<InboxPage />} />
        <Route path="m/:token" element={<ManageBookingPage />} />
        <Route path="m/:token/reschedule" element={<ManageReschedulePage />} />
        {plannedCustomer.map(([path, name]) => (
          <Route key={path} path={path} element={<PlannedScreen name={name} />} />
        ))}

        <Route path="business" element={<RequireProvider />}>
          <Route index element={<Navigate to="calendar" replace />} />
          <Route path="calendar" element={<CalendarPage />} />
          <Route path="requests" element={<RequestsPage />} />
          <Route path="notifications/failed" element={<FailedNotificationsPage />} />
          <Route path="services" element={<ServicesPage />} />
          <Route path="services/:serviceId" element={<ServiceEditorPage />} />
          <Route path="policies" element={<PoliciesPage />} />
          <Route path="schedules" element={<SchedulesPage />} />
          <Route path="schedules/review" element={<ReviewChangesPage />} />
          <Route path="team" element={<TeamPage />} />
          <Route path="team/staff/:staffId" element={<StaffDetailPage />} />
          <Route path="settings" element={<BusinessSettingsPage />} />
          <Route path="application" element={<ApplicationPage />} />
          <Route path="setup" element={<SetupPage />} />
          <Route path="link" element={<BookingLinkPage />} />
          {plannedProvider.map(([path, name]) => (
            <Route key={path} path={path} element={<PlannedScreen name={name} />} />
          ))}
          <Route path="*" element={<AreaNotFound />} />
        </Route>

        <Route path="admin" element={<RequireAdmin />}>
          <Route index element={<QueuesPage />} />
          <Route path="applications/:id" element={<ApplicationReviewPage />} />
          <Route path="disputes/:id" element={<DisputeCasePage />} />
          <Route path="reports/:id" element={<ReportCasePage />} />
          <Route path="providers/:id" element={<ProviderAdminPage />} />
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
