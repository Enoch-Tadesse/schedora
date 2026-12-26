import { useCallback } from "react";

import { useIdempotentAction } from "../../hooks/useIdempotentAction";
import { deskApi, type Booking } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { rewordTransition } from "../../lib/outcomes";

/** Approves a request, from the queue (PRV-08) or its panel (PRV-05). */
export function useApprove(b: Booking) {
  const approve = useCallback(
    async (key: string) => {
      try {
        return await deskApi.approve(b, key);
      } catch (error) {
        throw rewordTransition(error, messages.alreadyChanged);
      }
    },
    [b],
  );
  return useIdempotentAction(approve);
}

export function approvedText(b: Booking): string {
  return b.status === "confirmed" ? messages.approved : messages.approvedDeposit;
}
