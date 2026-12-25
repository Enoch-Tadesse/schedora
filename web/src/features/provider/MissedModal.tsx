import { useCallback } from "react";

import { deskApi, type Booking, type ProviderBooking } from "../../lib/bookingApi";
import { fillMessage, messages } from "../../lib/messages";
import { rewordError } from "../../lib/outcomes";
import { missedConsequences } from "./dayWindows";
import { ReasonModal } from "./ReasonModal";

/** PRV-16 Mark no-show. */
export function MissedModal({
  data,
  onDone,
  onStale,
  onClose,
}: {
  data: ProviderBooking;
  onDone: (booking: Booking) => void;
  onStale: () => void;
  onClose: () => void;
}) {
  const { booking, grace_minutes: grace } = data;
  const send = useCallback(
    async (reason: string, key: string) => {
      try {
        return await deskApi.noShow(booking, reason, key);
      } catch (error) {
        throw rewordError(error, {
          REPORT_OPEN: messages.reportOpenDesk,
          WINDOW_CLOSED: fillMessage(messages.windowMissed, { grace }),
        });
      }
    },
    [booking, grace],
  );
  return (
    <ReasonModal
      title={messages.markMissed}
      note={missedConsequences(data)}
      submitLabel={messages.markMissed}
      send={send}
      onDone={onDone}
      onStale={onStale}
      onClose={onClose}
    />
  );
}
