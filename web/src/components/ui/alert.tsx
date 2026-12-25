import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "cn"

const alertVariants = cva(
  "flex w-full items-start gap-3 rounded-lg px-4 py-3 [&>svg]:mt-0.5 [&>svg]:size-5 [&>svg]:shrink-0",
  {
    variants: {
      variant: {
        info: "bg-info-soft [&>svg]:text-info",
        warning: "bg-warning-soft [&>svg]:text-warning",
        danger: "bg-destructive-soft [&>svg]:text-destructive",
        success: "bg-success-soft [&>svg]:text-success",
      },
    },
    defaultVariants: {
      variant: "info",
    },
  }
)

function Alert({ className, variant, ...props }: React.ComponentProps<"div"> & VariantProps<typeof alertVariants>) {
  return <div data-slot="alert" className={cn(alertVariants({ variant }), className)} {...props} />
}

export { Alert }
