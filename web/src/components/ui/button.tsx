import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"
import { Slot } from "@radix-ui/react-slot"

const buttonVariants = cva(
  "relative inline-flex shrink-0 cursor-pointer items-center justify-center gap-2 rounded-lg border border-transparent font-semibold whitespace-nowrap no-underline transition-[background-color,border-color,color,transform] duration-150 ease-out active:not-disabled:scale-[0.98] disabled:cursor-not-allowed disabled:opacity-55 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-5",
  {
    variants: {
      variant: {
        default: "bg-primary-fill text-primary-foreground hover:not-disabled:bg-primary-fill-hover",
        // Quiet red: the full pitaya fill always means "go ahead".
        destructive:
          "border-destructive/35 bg-destructive-soft text-destructive hover:not-disabled:border-destructive",
        outline: "border-input/60 bg-card text-foreground hover:not-disabled:border-foreground hover:not-disabled:bg-accent",
        secondary: "bg-secondary text-secondary-foreground hover:not-disabled:bg-border",
        ghost: "text-primary hover:not-disabled:bg-primary-soft hover:not-disabled:text-primary-hover",
        inverse: "bg-white text-seed hover:not-disabled:bg-leaf-bright",
      },
      size: {
        default: "min-h-11 px-5",
        sm: "min-h-9 px-3 text-sm",
        lg: "min-h-13 px-7 text-lg",
        icon: "size-11",
      },
    },
    defaultVariants: {
      variant: "default",
      size: "default",
    },
  }
)

function Button({
  className,
  variant = "default",
  size = "default",
  asChild = false,
  ...props
}: React.ComponentProps<"button"> &
  VariantProps<typeof buttonVariants> & {
    asChild?: boolean
  }) {
  const Comp = asChild ? Slot : "button"

  return (
    <Comp
      data-slot="button"
      data-variant={variant}
      data-size={size}
      className={cn(buttonVariants({ variant, size, className }))}
      {...props}
    />
  )
}

export { Button, buttonVariants }
