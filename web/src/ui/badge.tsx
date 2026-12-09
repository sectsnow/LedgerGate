import type { ComponentProps } from "react";
import { cn } from "./utils";

export function Badge({ className, ...props }: ComponentProps<"span">) {
  return (
    <span
      data-slot="badge"
      className={cn("badge inline-flex w-fit items-center gap-1 rounded-full bg-secondary text-secondary-foreground [&_svg]:shrink-0", className)}
      {...props}
    />
  );
}
