import { useEffect, useId, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";

export interface ModalProps {
  title: string;
  onClose: () => void;
  children: ReactNode;
  /** A drawer fills the side of the screen, for longer content (UFS drawer type). */
  variant?: "modal" | "drawer";
}

/** A dialog over a scrim: Escape closes it and focus moves inside (UFS modal type). */
export function Modal({ title, onClose, children, variant = "modal" }: ModalProps) {
  const titleId = useId();
  const box = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);

  useEffect(() => {
    close.current = onClose;
  }, [onClose]);

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    box.current?.querySelector<HTMLElement>("input, select, textarea, button")?.focus();
    const onKey = (e: KeyboardEvent) => {
      // Only the dialog on top closes; it comes last in the document.
      const open = document.querySelectorAll('[role="dialog"]');
      if (e.key === "Escape" && open[open.length - 1] === box.current) {
        close.current();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      previous?.focus?.();
    };
  }, []);

  // Outside the page: a sticky column there would keep the shade below the header.
  return createPortal(
    <div className={variant === "drawer" ? "modal-scrim modal-scrim--drawer" : "modal-scrim"} role="presentation" onClick={(e) => e.target === e.currentTarget && onClose()}>
      <div ref={box} className="dialog stack" role="dialog" aria-modal="true" aria-labelledby={titleId}>
        <h2 id={titleId}>{title}</h2>
        {children}
      </div>
    </div>,
    document.body,
  );
}
