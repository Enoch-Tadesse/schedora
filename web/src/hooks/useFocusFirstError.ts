import { useEffect, type RefObject } from "react";

/**
 * After a failed submit, moves focus to the first invalid field in the form
 * (UFS §2.2). Pass a value that changes on every failed attempt, such as a counter.
 */
export function useFocusFirstError(formRef: RefObject<HTMLFormElement | null>, attempt: number): void {
  useEffect(() => {
    if (attempt === 0) {
      return;
    }
    const first = formRef.current?.querySelector<HTMLElement>('[aria-invalid="true"]');
    first?.focus();
  }, [formRef, attempt]);
}
