import { useId, useRef } from "react";

import { useConnectivity } from "../../app/contexts";
import { Button } from "../../components/Button";
import { Icon } from "../../components/Icon";
import { fillMessage, messages } from "../../lib/messages";
import { MAX_FILES, type Evidence } from "./useEvidence";

/** Chooses, uploads and lists up to five photos or documents. */
export function FilesField({ label, error, evidence }: { label: string; error?: string | null; evidence: Evidence }) {
  const input = useRef<HTMLInputElement>(null);
  const hintId = useId();
  const { writesDisabled } = useConnectivity();
  const problem = evidence.problem ?? error;
  return (
    <div className="field">
      <span className="field__label">{label}</span>
      <p className="field__hint" id={hintId}>
        {messages.filesHint}
      </p>
      {evidence.files.length > 0 ? (
        <ul className="list">
          {evidence.files.map((f) => (
            <li key={f.key} className="list__row">
              <span className="list__main">
                {f.id ? f.name : <span role="status">{fillMessage(messages.uploadingFile, { name: f.name })}</span>}
              </span>
              <Button variant="quiet" aria-label={fillMessage(messages.removeFile, { name: f.name })} onClick={() => evidence.remove(f.key)}>
                Remove
              </Button>
            </li>
          ))}
        </ul>
      ) : null}
      {problem ? (
        <p className="field__error" role="alert">
          <Icon name="error" />
          <span>{problem}</span>
        </p>
      ) : null}
      <input
        ref={input}
        type="file"
        hidden
        multiple
        aria-label={messages.addFiles}
        accept="image/jpeg,image/png,application/pdf"
        onChange={(e) => {
          evidence.add([...(e.target.files ?? [])]);
          e.target.value = ""; // choosing the same file again is a new choice
        }}
      />
      {evidence.files.length < MAX_FILES ? (
        <div>
          <Button variant="secondary" disabled={writesDisabled} aria-describedby={hintId} onClick={() => input.current?.click()}>
            {messages.addFiles}
          </Button>
        </div>
      ) : null}
    </div>
  );
}
