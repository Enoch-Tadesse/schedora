import { useState } from "react";

import { useTopMessage } from "../../app/contexts";
import { Button } from "../../components/Button";
import { Modal } from "../../components/Modal";
import { Notice } from "../../components/Notice";
import { messages } from "../../lib/messages";
import { turnOn, type PushState } from "../../lib/push";

/** BKG-08: an iPhone gives push only to an app on the Home Screen. */
function InstallSteps({ onClose }: { onClose: () => void }) {
  return (
    <Modal title={messages.installTitle} onClose={onClose}>
      <p>{messages.installWhy}</p>
      <ol className="steps">
        <li>{messages.installShare}</li>
        <li>{messages.installAdd}</li>
        <li>{messages.installOpen}</li>
      </ol>
      <div>
        <Button onClick={onClose}>{messages.done}</Button>
      </div>
    </Modal>
  );
}

/** BKG-07: says why before the browser asks. */
export function RemindersModal({ state, onClose }: { state: PushState; onClose: () => void }) {
  const { showMessage } = useTopMessage();
  const [pending, setPending] = useState(false);
  const [failed, setFailed] = useState(false);
  if (state === "install") {
    return <InstallSteps onClose={onClose} />;
  }
  const allow = async () => {
    setPending(true);
    setFailed(false);
    try {
      showMessage((await turnOn()) === "on" ? messages.remindersOn : messages.remindersRefused);
      onClose();
    } catch {
      setFailed(true);
      setPending(false);
    }
  };
  const blocked = state === "denied";
  return (
    <Modal title={messages.turnOnReminders} onClose={onClose}>
      <p>{blocked ? messages.remindersBlocked : messages.remindersWhy}</p>
      {failed ? (
        <Notice tone="danger" role="alert">
          {messages.remindersFailed}
        </Notice>
      ) : null}
      <div className="cluster">
        {blocked ? (
          <Button onClick={onClose}>{messages.close}</Button>
        ) : (
          <>
            <Button loading={pending} onClick={() => void allow()}>
              {failed ? messages.retry : messages.allowReminders}
            </Button>
            <Button variant="secondary" onClick={onClose}>
              {messages.notNow}
            </Button>
          </>
        )}
      </div>
    </Modal>
  );
}
