import type { ReactNode } from "react";

export interface EmptyStateProps {
  /** Why the list is empty. */
  title: string;
  children?: ReactNode;
  /** The next useful action (UFS §2.2). */
  action?: ReactNode;
}

export function EmptyState({ title, children, action }: EmptyStateProps) {
  return (
    <div className="empty-state">
      <h2>{title}</h2>
      {children ? <div className="muted">{children}</div> : null}
      {action}
    </div>
  );
}
