import type { ComponentProps } from "react";
import { cn } from "./utils";

export function Input({ className, ...props }: ComponentProps<"input">) {
  return (
    <input
      data-slot="input"
      className={cn("w-full min-w-0 rounded-md border border-input text-sm placeholder:text-muted-foreground disabled:cursor-not-allowed", className)}
      {...props}
    />
  );
}
