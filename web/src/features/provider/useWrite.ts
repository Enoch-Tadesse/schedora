import { useCallback, useState } from "react";

import { useConnectivity } from "../../app/contexts";
import { describeWriteError, type WriteFailure } from "../../lib/outcomes";
import { messages } from "../../lib/messages";

/** API field messages read "is required"; shown under a field they read "Required". */
export function fieldText(raw: string | undefined): string | undefined {
  if (!raw) {
    return undefined;
  }
  if (raw === "is required") {
    return "Required";
  }
  return raw.charAt(0).toUpperCase() + raw.slice(1);
}

export interface Write {
  run: <T>(action: () => Promise<T>) => Promise<T | undefined>;
  pending: boolean;
  /** The failure to show above the action; field failures say "check the fields". */
  failure: WriteFailure | null;
  /** Field errors from the last attempt, ready to show. */
  fieldError: (name: string) => string | undefined;
  /** Changes on every failed attempt: feed it to useFocusFirstError. */
  attempt: number;
  canRun: boolean;
  setFieldErrors: (fields: Record<string, string>) => void;
  clear: () => void;
}

/** One form's write: pending state, failure mapping (UFS §2.3) and field errors. */
export function useWrite(): Write {
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<WriteFailure | null>(null);
  const [attempt, setAttempt] = useState(0);
  const { writesDisabled } = useConnectivity();

  const run = useCallback(async <T,>(action: () => Promise<T>) => {
    setPending(true);
    setFailure(null);
    try {
      return await action();
    } catch (error) {
      const f = describeWriteError(error);
      setFailure(f.fields && Object.keys(f.fields).length > 0 ? { ...f, message: messages.fixErrors } : f);
      setAttempt((n) => n + 1);
      return undefined;
    } finally {
      setPending(false);
    }
  }, []);

  const setFieldErrors = useCallback((fields: Record<string, string>) => {
    setFailure({ message: messages.fixErrors, fields });
    setAttempt((n) => n + 1);
  }, []);

  const clear = useCallback(() => setFailure(null), []);
  const fieldError = useCallback((name: string) => fieldText(failure?.fields?.[name]), [failure]);

  return { run, pending, failure, fieldError, attempt, canRun: !pending && !writesDisabled, setFieldErrors, clear };
}
