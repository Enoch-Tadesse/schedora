import { messages } from "../lib/messages";

export interface SkeletonProps {
  /** Number of placeholder rows. */
  rows?: number;
  variant?: "line" | "block";
}

/** Placeholder for a content region on first load; no full-screen spinners (UFS §2.2). */
export function Skeleton({ rows = 3, variant = "block" }: SkeletonProps) {
  return (
    <div className="stack" role="status" aria-label={messages.loading}>
      {Array.from({ length: rows }, (_, i) => (
        <span key={i} className={`skeleton skeleton--${variant}`} />
      ))}
    </div>
  );
}
