import React from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Check } from "lucide-react";
import { Input } from "../ui/input";
import { HintButton } from "./HintButton";
import { cn } from "../../lib/utils";

export const DIALOG_STEPS = [
  { id: "agent", label: "Agent", sub: "type, mode, LLM" },
  { id: "repos", label: "Repositories", sub: "cloned at creation" },
  { id: "caps", label: "Capabilities", sub: "what runs alongside" },
  { id: "skills", label: "Skills", sub: "library skills" },
  { id: "creds", label: "Credentials", sub: "keys, env secrets" },
  { id: "review", label: "Review", sub: "summary" },
];

export function DialogStepper({
  activeStep,
  onStepChange,
  name,
  onNameChange,
  editing,
  error,
  agentType,
  mode,
  stepStatus = [],
  visitedSteps = [],
  children,
}) {
  const stepIndex = DIALOG_STEPS.findIndex((s) => s.id === activeStep);

  return (
    <>
      <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-3 sm:px-6 sm:py-4">
        <DialogPrimitive.Title className="shrink-0 text-lg font-semibold text-foreground">
          {editing ? "Edit agent" : "New instance"}
        </DialogPrimitive.Title>
        <div className="min-w-0 flex-1 max-w-xs">
          <div className="flex items-center gap-1.5">
            <Input
              aria-label="Agent name"
              required
              disabled={editing}
              pattern="[a-z0-9]([a-z0-9\\-]*[a-z0-9])?"
              maxLength={63}
              placeholder="my-team-opencode"
              value={name}
              onChange={(event) => onNameChange(event.target.value)}
              className={error ? "border-destructive" : ""}
            />
            <HintButton tip="name" />
          </div>
          {error && <p className="mt-1 text-xs text-destructive">{error}</p>}
          {editing && !error && <p className="mt-1 text-xs text-muted-foreground flex items-center gap-1">
            <span className="inline-block h-3 w-3">🔒</span> set at creation
          </p>}
        </div>
        <div className="hidden items-center gap-1.5 sm:flex">
          <span className="rounded-sm border px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
            {agentType || "opencode"}
          </span>
          <span className="rounded-sm border px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
            {mode || "persistent"}
          </span>
        </div>
      </div>

      {/* Desktop tabs */}
      <nav className="hidden border-b border-border sm:flex" aria-label="Instance setup steps">
        {DIALOG_STEPS.map((step, index) => {
          const isActive = step.id === activeStep;
          const status = stepStatus[index];
          const visited = visitedSteps.includes(step.id);
          const checkOk = status !== "error";
          const done = visited && checkOk;
          return (
            <button
              key={step.id}
              type="button"
              onClick={() => onStepChange(step.id)}
              aria-current={isActive ? "step" : undefined}
              className={cn(
                "relative flex flex-1 items-center gap-2 border-b-2 px-3 py-2.5 text-left transition-colors",
                isActive
                  ? "border-b-accent text-accent"
                  : "border-b-transparent text-muted-foreground hover:text-foreground"
              )}
            >
              <span
                className={cn(
                  "flex h-5.5 w-5.5 shrink-0 items-center justify-center rounded-full border text-[11px] font-bold",
                  isActive ? "bg-accent text-accent-foreground border-transparent" : done ? "border-emerald-500/60 text-emerald-500" : "border-border"
                )}
              >
                {done ? <Check className="h-3 w-3" /> : index + 1}
              </span>
              <span className="min-w-0">
                <span className={cn("block text-[13px] font-semibold", isActive && "text-accent")}>{step.label}</span>
                <span className="block text-[11px] text-muted-foreground">{step.sub}</span>
              </span>
              {status === "error" && <span className="absolute -top-0.5 left-6 h-2 w-2 rounded-full bg-red-500" title="Blocking error" />}
              {status === "warning" && <span className="absolute -top-0.5 left-6 h-2 w-2 rounded-full bg-amber-500" title="Warning" />}
            </button>
          );
        })}
      </nav>

      {/* Narrow compact stepper */}
      <div className="flex items-center gap-2 border-b border-border px-4 py-2 sm:hidden">
        <span className="text-xs font-semibold text-foreground">Step {stepIndex + 1}/6 · {DIALOG_STEPS[stepIndex]?.label || DIALOG_STEPS[0].label}</span>
        <select
          value={activeStep}
          onChange={(event) => onStepChange(event.target.value)}
          className="min-w-0 flex-1 rounded-md border border-border bg-background px-2 py-1 text-xs"
          aria-label="Choose setup step"
        >
          {DIALOG_STEPS.map((step, i) => (
            <option key={step.id} value={step.id}>
              {i + 1}. {step.label}{stepStatus[i] === "error" ? " (!)" : ""}
            </option>
          ))}
        </select>
        <div className="flex items-center gap-1" aria-hidden="true">
          {DIALOG_STEPS.map((step, i) => (
            <span
              key={step.id}
              className={cn(
                "h-2 w-2 rounded-full",
                i === stepIndex ? "bg-accent" : stepStatus[i] === "error" ? "bg-red-500" : stepStatus[i] === "warning" ? "bg-amber-500" : "bg-muted-foreground/30"
              )}
            />
          ))}
        </div>
      </div>
      {children}
    </>
  );
}
