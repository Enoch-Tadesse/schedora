import type { ReactNode } from "react";
import { Navigate, useLocation } from "react-router-dom";

import { QueryView } from "../../components/QueryView";
import type { Booking } from "../../lib/bookingApi";
import { useMe } from "../auth/useAuth";
import { useBooking } from "./queries";

/** Sends guests to sign in and back to this address. */
export function SignedIn({ children }: { children: ReactNode }) {
  const me = useMe();
  const location = useLocation();
  if (me.data === null) {
    return <Navigate to={`/sign-in?return_to=${encodeURIComponent(location.pathname + location.search)}`} replace />;
  }
  return <QueryView query={me}>{() => children}</QueryView>;
}

export function BookingGate({ bookingId, children }: { bookingId: string; children: (booking: Booking) => ReactNode }) {
  const me = useMe();
  const query = useBooking(bookingId, Boolean(me.data));
  return (
    <SignedIn>
      <QueryView query={query}>{children}</QueryView>
    </SignedIn>
  );
}
