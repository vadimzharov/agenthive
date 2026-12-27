import React from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { cn } from "../../lib/utils";

export const Dialog = DialogPrimitive.Root;
export const DialogTrigger = DialogPrimitive.Trigger;

export function DialogContent({ className, children, size = "md", ...props }) {
  const width = size === "xl" ? "max-w-4xl" : size === "lg" ? "max-w-2xl" : "max-w-lg";
  return (
    <DialogPrimitive.Portal>
      <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/50 data-[state=open]:animate-in data-[state=open]:fade-in" />
      <DialogPrimitive.Content
        className={cn(
          "fixed left-1/2 top-1/2 z-50 w-[92vw] -translate-x-1/2 -translate-y-1/2 rounded-lg border border-border bg-card shadow-lg",
          "max-h-[88vh] overflow-y-auto scrollbar-thin",
          width,
          className
        )}
        {...props}
      >
        {children}
        <DialogPrimitive.Close className="absolute right-4 top-4 z-[70] rounded-sm opacity-60 transition-opacity hover:opacity-100 focus-visible:outline-none">
          <X className="h-4 w-4" />
          <span className="sr-only">Close</span>
        </DialogPrimitive.Close>
      </DialogPrimitive.Content>
    </DialogPrimitive.Portal>
  );
}

export function DialogHeader({ title, description, actions }) {
  return (
    <div className="flex min-w-0 items-start justify-between gap-3 px-6 pt-6 pb-2">
      <div className={actions ? "min-w-0 pr-16" : "min-w-0"}>
      <DialogPrimitive.Title className="break-words text-lg font-semibold text-foreground">{title}</DialogPrimitive.Title>
      {description ? (
        <DialogPrimitive.Description className="mt-1 text-sm text-muted-foreground">
          {description}
        </DialogPrimitive.Description>
      ) : null}
      </div>
      {actions && <div className="absolute right-12 top-[10px] z-[70]">{actions}</div>}
    </div>
  );
}

export function DialogFooter({ className, ...props }) {
  return (
    <div
      className={cn("flex flex-wrap items-center justify-end gap-2 px-6 py-3 sm:py-4 border-t border-border bg-muted/40", className)}
      {...props}
    />
  );
}

export function DialogBody({ className, ...props }) {
  return <div className={cn("px-6 pb-2", className)} {...props} />;
}
