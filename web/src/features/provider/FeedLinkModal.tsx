import { useState } from "react";

import { useTopMessage } from "../../app/contexts";
import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { Field } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { deskApi } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { useWrite } from "./useWrite";

/** PRV-41 Calendar feed link: the address is shown once and never stored here. */
export function FeedLinkModal({ providerId, staffId, onClose }: { providerId: string; staffId: string; onClose: () => void }) {
  const [url, setUrl] = useState<string | null>(null);
  const write = useWrite();
  const { showMessage } = useTopMessage();
  const create = async () => {
    const made = await write.run(() => deskApi.feedLink(providerId, staffId));
    if (made) {
      setUrl(made.feed_url);
    }
  };
  const copy = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      showMessage(messages.copied);
    } catch {
      showMessage(messages.copyFailed);
    }
  };
  return (
    <Modal title={messages.feedLink} onClose={onClose}>
      {url ? (
        <>
          <p>{messages.feedOnce}</p>
          <Field label="Link" readOnly value={url} onFocus={(e) => e.currentTarget.select()} />
        </>
      ) : (
        <p>{messages.feedWarning}</p>
      )}
      <p className="small muted">{messages.feedPrivacy}</p>
      <ActionError failure={write.failure} />
      <div className="cluster">
        {url ? (
          <Button onClick={() => void copy(url)}>Copy</Button>
        ) : (
          <Button loading={write.pending} disabled={!write.canRun} onClick={() => void create()}>
            {messages.createLink}
          </Button>
        )}
        <Button variant="quiet" onClick={onClose}>
          {messages.close}
        </Button>
      </div>
    </Modal>
  );
}
