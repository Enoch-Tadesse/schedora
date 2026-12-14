import type { ReactNode } from "react";

import { Skeleton } from "../../components/Skeleton";
import { NotFoundPage } from "../../components/StatusPages";
import type { Membership } from "../../lib/api";
import { useBusiness } from "./business";

export interface BusinessGateProps {
  /** Owner-only screens show GLB-06 to other roles, never a "forbidden" page (NFR-019). */
  ownerOnly?: boolean;
  children: (business: Membership) => ReactNode;
}

export function BusinessGate({ ownerOnly = false, children }: BusinessGateProps) {
  const business = useBusiness();
  if (!business) {
    return <Skeleton />;
  }
  if (ownerOnly && business.role !== "owner") {
    return <NotFoundPage home="/business/calendar" />;
  }
  return <>{children(business)}</>;
}
