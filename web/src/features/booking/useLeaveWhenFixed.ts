import { useEffect, useRef } from "react";
import { useNavigate } from "react-router-dom";

import { useTopMessage } from "../../app/contexts";
import { messages } from "../../lib/messages";

/** Leaves a screen for its booking once the booking can't be moved at all, and says why. */
export function useLeaveWhenFixed(fixed: boolean, to: string) {
  const navigate = useNavigate();
  const { showMessage } = useTopMessage();
  const wasOpen = useRef(false);
  useEffect(() => {
    if (!fixed) {
      wasOpen.current = true;
      return;
    }
    // A booking that ended while this was open explains itself.
    if (!wasOpen.current) {
      showMessage(messages.cannotChange);
    }
    navigate(to, { replace: true });
  }, [fixed, navigate, showMessage, to]);
}
