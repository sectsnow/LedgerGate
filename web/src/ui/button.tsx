import type { ComponentProps } from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "./utils";

const buttonVariants = cva(
  "inline-flex items-center justify-center gap-2 rounded-md font-medium disabled:cursor-not-allowed [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        default: "primary",
        outline: "secondary",
        ghost: "icon-button",
        inherit: "",
      },
    },
    defaultVariants: { variant: "default" },
  },
);

export function Button({ className, variant, size, ...props }: ComponentProps<"button"> & VariantProps<typeof buttonVariants> & {
  size?: "sm" | "lg";
}) {
  return <button data-slot="button" data-size={size} className={cn(buttonVariants({ variant }), className)} {...props} />;
}
