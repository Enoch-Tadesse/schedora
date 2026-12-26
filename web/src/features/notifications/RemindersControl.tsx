import { useState } from "react";

import { useTopMessage } from "../../app/contexts";
import { Button } from "../../components/Button";
import { messages } from "../../lib/messages";
import { turnOff } from "../../lib/push";
import { RemindersModal } from "./RemindersModal";
import { usePush } from "./usePush";

/** Turn on reminders on a booking (CUS-02), while this browser gets none. */
export function TurnOnReminders() {
  const { state, reload } = usePush();
  const [open, setOpen] = useState(false);
  if (state === undefined || state === "on" || state === "unsupported") {
    return null;
  }
  return (
    <>
      <Button variant="secondary" onClick={() => setOpen(true)}>
        {messages.turnOnReminders}
      </Button>
      {open ? (
        <RemindersModal
          state={state}
          onClose={() => {
            setOpen(false);
            void reload();
          }}
        />
      ) : null}
    </>
  );
}

/** Reminders on or off for this device (CUS-11). */
export function DeviceReminders() {
  const { showMessage } = useTopMessage();
  const { state, reload } = usePush();
  const [pending, setPending] = useState(false);
  if (state === undefined) {
    return null;
  }
  const off = async () => {
    setPending(true);
    await turnOff();
    await reload();
    setPending(false);
    showMessage(messages.remindersOff);
  };
  return (
    <div className="switch-line">
      <div className="list__main">
        <strong>{messages.remindersHere}</strong>
        <span className="small muted">{state === "on" ? messages.on : state === "unsupported" ? messages.remindersUnsupported : messages.off}</span>
      </div>
      {state === "on" ? (
        <Button variant="secondary" loading={pending} onClick={() => void off()}>
          {messages.turnOffReminders}
        </Button>
      ) : (
        <TurnOnReminders />
      )}
    </div>
  );
}
