import { useFormGuard, useUpdate } from "../app/contexts";
import { messages } from "../lib/messages";
import { Button } from "./Button";
import { Icon } from "./Icon";

/**
 * GLB-05, first stage: a waiting service worker shows a dismissible
 * "Update available" notice, only on screens without unsaved typed text.
 */
export function UpdateNotice() {
  const { available, required, dismissed, updating, dismiss, applyUpdate } = useUpdate();
  const guard = useFormGuard();
  if (!available || required || dismissed || (guard?.dirtyForms ?? 0) > 0) {
    return null;
  }
  return (
    <div className="banner banner--update" role="status">
      <div className="banner__inner">
        <Icon name="update" />
        <div className="banner__body">
          <p>
            <strong>{messages.updateAvailable}</strong>
          </p>
          <p className="banner__meta">{messages.updateAvailableHint}</p>
        </div>
        <div className="cluster">
          <Button variant="primary" loading={updating} onClick={applyUpdate}>
            {updating ? messages.updating : messages.update}
          </Button>
          <button type="button" className="icon-button" onClick={dismiss}>
            <Icon name="close" label={messages.dismiss} />
          </button>
        </div>
      </div>
    </div>
  );
}
