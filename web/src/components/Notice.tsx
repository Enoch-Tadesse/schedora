import type { ReactNode } from "react";

import { Icon, type IconName } from "./Icon";

export type NoticeTone = "info" | "warning" | "danger" | "success";

const toneIcon: Record<NoticeTone, IconName> = {
  info: "info",
  warning: "alert",
  danger: "error",
  success: "check",
};

export interface NoticeProps {
  tone: NoticeTone;
  children: ReactNode;
  /** Use "alert" for errors that appear after an action, so screen readers hear them. */
  role?: "alert" | "status";
  action?: ReactNode;
}

/** An inline message above the action it concerns (UFS §2.2). Colour is never the only signal. */
export function Notice({ tone, children, role, action }: NoticeProps) {
  return (
    <div className={`notice notice--${tone}`} role={role}>
      <Icon name={toneIcon[tone]} />
      <div className="notice__body">
        <div>{children}</div>
        {action ? <div>{action}</div> : null}
      </div>
    </div>
  );
}
