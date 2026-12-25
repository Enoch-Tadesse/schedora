import type { ButtonHTMLAttributes, ReactNode } from "react";
import { cn } from "cn";
import { Link, type LinkProps } from "react-router-dom";

import { Button as BaseButton, buttonVariants } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";

export type ButtonVariant = "primary" | "secondary" | "quiet" | "danger" | "inverse";

const variants = {
  primary: "default",
  secondary: "outline",
  quiet: "ghost",
  danger: "destructive",
  inverse: "inverse",
} as const;

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  block?: boolean;
  /** Shows an inline spinner and disables the button until the response arrives (UFS §2.2). */
  loading?: boolean;
  children: ReactNode;
}

export function Button({ variant = "primary", block, loading = false, disabled, className, type = "button", children, ...rest }: ButtonProps) {
  return (
    <BaseButton
      {...rest}
      type={type}
      variant={variants[variant]}
      className={cn(block && "w-full", className)}
      disabled={disabled || loading}
      aria-busy={loading || undefined}
    >
      {loading ? <Spinner role={undefined} aria-label={undefined} aria-hidden="true" data-icon="inline-start" /> : null}
      {children}
    </BaseButton>
  );
}

export interface ButtonLinkProps extends LinkProps {
  variant?: ButtonVariant;
  block?: boolean;
}

export function ButtonLink({ variant = "primary", block, className, ...rest }: ButtonLinkProps) {
  return <Link {...rest} className={cn(buttonVariants({ variant: variants[variant] }), block && "w-full", className)} />;
}

export interface ButtonAnchorProps extends React.ComponentProps<"a"> {
  variant?: ButtonVariant;
  block?: boolean;
}

/** An address outside the app: a phone number, directions, a file or a sign-in. */
export function ButtonAnchor({ variant = "secondary", block, className, ...rest }: ButtonAnchorProps) {
  return <a {...rest} className={cn(buttonVariants({ variant: variants[variant] }), block && "w-full", className)} />;
}
