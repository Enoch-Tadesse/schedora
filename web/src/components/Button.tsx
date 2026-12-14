import type { ButtonHTMLAttributes, ReactNode } from "react";
import { Link, type LinkProps } from "react-router-dom";

export type ButtonVariant = "primary" | "secondary" | "quiet" | "danger";

function classes(variant: ButtonVariant, block: boolean | undefined, extra: string | undefined): string {
  return ["button", `button--${variant}`, block ? "button--block" : "", extra ?? ""].filter(Boolean).join(" ");
}

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  block?: boolean;
  /** Shows an inline spinner and disables the button until the response arrives (UFS §2.2). */
  loading?: boolean;
  children: ReactNode;
}

export function Button({
  variant = "primary",
  block,
  loading = false,
  disabled,
  className,
  type = "button",
  children,
  ...rest
}: ButtonProps) {
  return (
    <button
      {...rest}
      type={type}
      className={classes(variant, block, className)}
      disabled={disabled || loading}
      aria-busy={loading || undefined}
    >
      {loading ? <span className="button__spinner" aria-hidden="true" /> : null}
      {children}
    </button>
  );
}

export interface ButtonLinkProps extends LinkProps {
  variant?: ButtonVariant;
  block?: boolean;
}

export function ButtonLink({ variant = "primary", block, className, ...rest }: ButtonLinkProps) {
  return <Link {...rest} className={classes(variant, block, className)} />;
}
