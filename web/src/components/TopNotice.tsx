import { useEffect } from "react";

export interface TopNoticeProps {
  message: string | null;
  onDismiss: () => void;
}

const TOP_NOTICE_MS = 2000;

export function TopNotice({ message, onDismiss }: TopNoticeProps) {
  useEffect(() => {
    if (!message) {
      return;
    }
    const timer = window.setTimeout(onDismiss, TOP_NOTICE_MS);
    return () => window.clearTimeout(timer);
  }, [message, onDismiss]);

  if (!message) {
    return null;
  }

  return (
    <div
      role="status"
      aria-live="polite"
      style={{
        position: "fixed",
        top: "0.75rem",
        left: "50%",
        transform: "translateX(-50%)",
        zIndex: 1000,
        background: "#111827",
        color: "#ffffff",
        padding: "0.5rem 1rem",
        borderRadius: "0.375rem",
        boxShadow: "0 4px 12px rgba(0,0,0,0.15)",
      }}
    >
      {message}
    </div>
  );
}
