import { useCallback, useRef, useState } from "react";

import { ApiError } from "../../lib/api";
import { caseApi, type UploadPurpose } from "../../lib/bookingApi";
import { fillMessage, messages } from "../../lib/messages";
import { describeWriteError } from "../../lib/outcomes";

export const MAX_FILES = 5;
const MAX_BYTES = 5 * 1024 * 1024;

export interface EvidenceFile {
  key: number;
  name: string;
  /** Set once the file is uploaded. */
  id: string | null;
}

function uploadProblem(error: unknown, name: string): string {
  if (error instanceof ApiError) {
    if (error.status === 413) {
      return fillMessage(messages.fileTooLarge, { name });
    }
    if (error.status === 415) {
      return fillMessage(messages.fileType, { name });
    }
    if (error.status === 429) {
      return describeWriteError(error).message;
    }
  }
  return fillMessage(messages.fileFailed, { name });
}

/** Files are uploaded as they are chosen, so that sending the form is quick. */
export function useEvidence(purpose: UploadPurpose = "evidence") {
  const [files, setFiles] = useState<EvidenceFile[]>([]);
  const [problem, setProblem] = useState<string | null>(null);
  const nextKey = useRef(0);

  const add = useCallback(
    (chosen: File[]) => {
      setProblem(null);
      const room = MAX_FILES - files.length;
      if (chosen.length > room) {
        setProblem(messages.tooManyFiles);
      }
      for (const file of chosen.slice(0, room)) {
        if (file.size > MAX_BYTES) {
          setProblem(fillMessage(messages.fileTooLarge, { name: file.name }));
          continue;
        }
        const key = nextKey.current++;
        setFiles((all) => [...all, { key, name: file.name, id: null }]);
        caseApi.upload(file, purpose).then(
          ({ id }) => setFiles((all) => all.map((f) => (f.key === key ? { ...f, id } : f))),
          (error: unknown) => {
            setFiles((all) => all.filter((f) => f.key !== key));
            setProblem(uploadProblem(error, file.name));
          },
        );
      }
    },
    [files.length, purpose],
  );
  const remove = useCallback((key: number) => setFiles((all) => all.filter((f) => f.key !== key)), []);

  return { files, problem, add, remove, uploading: files.some((f) => f.id === null), ids: files.flatMap((f) => f.id ?? []) };
}

export type Evidence = ReturnType<typeof useEvidence>;
