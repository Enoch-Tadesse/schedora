import { useEffect, useState } from "react";

import { deviceKeys, readDevice, writeDevice } from "../../lib/device";
import type { PushState } from "../../lib/push";
import { RemindersModal } from "./RemindersModal";
import { usePush } from "./usePush";

/** Explains reminders after the first booking on a device, once (BKG-04, AC-028). */
export function OfferReminders() {
  const { state, reload } = usePush();
  const [offer, setOffer] = useState<PushState | null>(null);
  useEffect(() => {
    if ((state === "off" || state === "install") && !readDevice(deviceKeys.remindersOffered)) {
      writeDevice(deviceKeys.remindersOffered, "yes");
      setOffer(state);
    }
  }, [state]);
  return offer ? (
    <RemindersModal
      state={offer}
      onClose={() => {
        setOffer(null);
        void reload();
      }}
    />
  ) : null;
}
