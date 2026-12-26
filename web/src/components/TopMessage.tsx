import { Link } from "react-router-dom";

import type { TopMessageAction } from "../app/contexts";
import { messages } from "../lib/messages";
import { Icon } from "./Icon";

export interface TopMessageProps {
  message: { id: number; text: string; action?: TopMessageAction } | null;
  onDone: () => void;
}

/**
 * GLB-02: one sentence for 2 seconds, dropped from under the header band.
 * The live region is always mounted so screen readers announce each message politely.
 */
export function TopMessage({ message, onDone }: TopMessageProps) {
  return (
    <div role="status" aria-live="polite" aria-atomic="true">
      {message ? (
        <div className="top-message" key={message.id}>
          <Icon name="tick" className="top-message__sun" />
          <span className="top-message__text">{message.text}</span>
          {message.action ? (
            <Link className="top-message__action" to={message.action.to} onClick={onDone}>
              {message.action.label || messages.view}
            </Link>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
