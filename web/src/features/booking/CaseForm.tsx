import { useState, type FormEvent, type ReactNode } from "react";

import { ActionError } from "../../components/ActionError";
import { Button } from "../../components/Button";
import { TextAreaField } from "../../components/Field";
import { Modal } from "../../components/Modal";
import type { IdempotentAction } from "../../hooks/useIdempotentAction";
import { useLeaveConfirmation } from "../../hooks/useLeaveConfirmation";
import { messages } from "../../lib/messages";
import { FilesField } from "./FilesField";
import { useEvidence } from "./useEvidence";

/** The text and files of a dispute (CUS-06) or a report (CUS-07). */
export function CaseForm<T>({
  label,
  textField,
  dirty,
  check,
  action,
  onSend,
  onRefresh,
  onLeave,
  children,
}: {
  label: string;
  /** The text's name in the API, for its field errors. */
  textField: string;
  /** Something was chosen in children. */
  dirty?: boolean;
  /** Checks children on submit; false stops it. */
  check?: () => boolean;
  action: IdempotentAction<[string, string[]], T>;
  onSend: (result: T) => void;
  onRefresh: () => void;
  onLeave: () => void;
  children?: ReactNode;
}) {
  const [text, setText] = useState("");
  const [short, setShort] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const [sent, setSent] = useState(false);
  const evidence = useEvidence();
  const written = !sent && (text.trim() !== "" || evidence.files.length > 0 || Boolean(dirty));
  useLeaveConfirmation(written);
  const length = [...text.trim()].length;
  const valid = length >= 10 && length <= 2000;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setShort(!valid);
    const rest = check?.() ?? true;
    if (!valid || !rest || evidence.uploading) {
      return;
    }
    const done = await action.run(text.trim(), evidence.ids);
    if (done) {
      setSent(true);
      onSend(done);
    }
  };

  return (
    <form className="stack" noValidate onSubmit={(e) => void submit(e)}>
      {children}
      <TextAreaField
        label={label}
        hint={messages.explanationHint}
        rows={5}
        maxLength={2000}
        value={text}
        error={(short && !valid) || action.failure?.fields?.[textField] ? messages.explanationLength : null}
        onChange={(e) => setText(e.target.value)}
      />
      <FilesField label={messages.files} evidence={evidence} />
      <ActionError failure={action.failure} retryIn={action.retryIn} onRefresh={onRefresh} />
      {evidence.uploading ? <p className="small muted">{messages.uploadWait}</p> : null}
      <div className="cluster">
        <Button type="submit" loading={action.pending} disabled={!action.canRun || evidence.uploading}>
          {messages.submit}
        </Button>
        <Button variant="secondary" onClick={() => (written ? setLeaving(true) : onLeave())}>
          {messages.goBack}
        </Button>
      </div>
      {leaving ? (
        <Modal title={messages.discardText} onClose={() => setLeaving(false)}>
          <div className="cluster">
            <Button variant="danger" onClick={onLeave}>
              {messages.discard}
            </Button>
            <Button variant="secondary" onClick={() => setLeaving(false)}>
              {messages.keepEditing}
            </Button>
          </div>
        </Modal>
      ) : null}
    </form>
  );
}

