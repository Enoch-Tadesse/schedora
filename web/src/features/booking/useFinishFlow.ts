import { useCallback, useEffect } from "react";
import { useLocation, useNavigate } from "react-router-dom";

/** Navigation state of the flow's entries. */
export interface FlowState {
  /** How many flow entries lie before this one. */
  depth?: number;
  /** Why the customer was sent back to this step. */
  notice?: string;
  /** The rejected time: its day stays open while another time is chosen. */
  around?: string;
  /** Where "Start again" leads once the unresolved request is forgotten (BKG-05). */
  restart?: string;
}

let finished: string | null = null;

export function useFlowState(): FlowState {
  return (useLocation().state as FlowState | null) ?? {};
}

/**
 * Opens the result page in place of the whole flow, so Back leads to the
 * business and never to a form that could submit again (UFS §2.6, BKG-04).
 */
export function useFinishFlow(): (bookingId: string) => void {
  const navigate = useNavigate();
  const { depth = 0 } = useFlowState();
  return useCallback(
    (bookingId: string) => {
      const target = `/bookings/${encodeURIComponent(bookingId)}/created`;
      if (depth > 0) {
        finished = target;
        navigate(-depth);
      } else {
        navigate(target, { replace: true });
      }
    },
    [depth, navigate],
  );
}

/** Used by the flow page: replaces its first entry once the flow has finished. */
export function useFlowEnd(): void {
  const navigate = useNavigate();
  const location = useLocation();
  useEffect(() => {
    if (finished) {
      const target = finished;
      finished = null;
      navigate(target, { replace: true });
    }
  }, [location, navigate]);
}
