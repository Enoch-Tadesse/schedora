import { useMutation } from "@tanstack/react-query";

import { Icon } from "../../components/Icon";
import { Notice } from "../../components/Notice";
import { fileHref, openFile, type StoredFile } from "../../lib/adminApi";
import { fillMessage, messages } from "../../lib/messages";
import { fileText } from "./adminText";

/** Uploaded documents, each opening in a new tab. */
export function Files({ files }: { files: StoredFile[] }) {
  const open = useMutation({ mutationFn: openFile });
  if (files.length === 0) {
    return <p className="muted">{messages.noEvidence}</p>;
  }
  return (
    <>
      <ul className="list">
        {files.map((file, i) => (
          <li key={file.id}>
            <Icon name="file" />
            <div className="list__main">
              <a
                href={fileHref(file.id)}
                target="_blank"
                rel="noreferrer"
                onClick={(event) => {
                  event.preventDefault();
                  open.mutate(file.id);
                }}
              >
                {fillMessage(messages.documentName, { number: i + 1 })}
              </a>
              <span className="small muted">{fileText(file)}</span>
            </div>
          </li>
        ))}
      </ul>
      {open.isError ? <Notice tone="danger">{messages.fileNotOpened}</Notice> : null}
    </>
  );
}
