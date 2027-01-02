import React from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Check, Lock, X } from "lucide-react";
import { HintButton } from "./HintButton";
import { cn } from "../../lib/utils";

// Every step the dialog can have, in order (#245 mockups, 01-agent.png).
// Network and Parameters are there only when the dialog has them.
export const DIALOG_STEPS = [
  { id: "agent", label: "Agent", sub: "type, mode, LLM" },
  { id: "repos", label: "Repositories", sub: "cloned at creation" },
  { id: "caps", label: "Capabilities", sub: "from the catalog" },
  { id: "skills", label: "Skills", sub: "built-in + library" },
  { id: "creds", label: "Credentials", sub: "keys, env secrets" },
  { id: "network", label: "Network", sub: "proxy, presets" },
  { id: "parameters", label: "Parameters", sub: "what deployers fill" },
  { id: "review", label: "Review", sub: "summary" },
];

// Small uppercase outlined label, as in the mockup's header pills.
export function Pill({ className, children }) {
  return (
    <span className={cn("inline-flex items-center gap-1 rounded-[5px] border border-border px-1.5 py-px text-[10px] font-semibold uppercase tracking-[0.05em] text-muted-foreground", className)}>
      {children}
    </span>
  );
}

// What a step's marker shows (mockup.html, render()): the active step's
// number filled; a check on a step before the active one that has no
// blocking error (never in edit mode); otherwise the plain number.
export function stepMarker({ index, activeIndex, status, editing }) {
  if (index === activeIndex) return "active";
  if (!editing && index < activeIndex && status !== "error") return "done";
  return "todo";
}

// Header (title, name, type/mode pills) and the step tabs. On narrow
// screens the tabs become "Step n/6" with a jump menu and dots.
export function DialogStepper({
  activeStep,
  onStepChange,
  name,
  onNameChange,
  onNameBlur,
  editing,
  error,
  agentType,
  mode,
  stepIds = DIALOG_STEPS.map((step) => step.id),
  stepStatus = [],
  stepChanged = [],
  visitedSteps = [],
  templateControls,
  templateMode = false,
  templateTitle,
  headerAction,
  children,
}) {
  const steps = DIALOG_STEPS.filter((step) => stepIds.includes(step.id));
  const stepIndex = Math.max(0, steps.findIndex((s) => s.id === activeStep));

  return (
    <>
      <div className="px-5 pt-4 pr-24">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <DialogPrimitive.Title className="m-0 max-w-full break-words text-[17px] font-semibold text-foreground">
            {templateMode ? templateTitle : editing ? "Edit agent" : "New instance"}
          </DialogPrimitive.Title>
          {!editing && templateControls}
          <div className="flex min-w-0 max-w-[380px] flex-[0_1_380px] items-center gap-2">
            {editing ? (
              <>
                <span className="truncate text-[15px] font-semibold">{name}</span>
                <HintButton tip="name" />
                <span className="flex shrink-0 items-center gap-1 text-[11px] text-muted-foreground"><Lock className="h-[11px] w-[11px]" /> set at creation</span>
              </>
            ) : (
              <>
              <label htmlFor="instance-name" className="text-xs font-semibold text-muted-foreground">Name</label>
              <HintButton tip="name" />
              <input
                id="instance-name"
                aria-label={templateMode ? "Template name" : "Agent name"}
                aria-invalid={!!error}
                required
                pattern={templateMode ? undefined : "[a-z0-9]([a-z0-9\\-]*[a-z0-9])?"}
                maxLength={63}
                placeholder={templateMode ? "Team developer" : "my-team-opencode"}
                value={name}
                onChange={(event) => onNameChange(event.target.value)}
                onBlur={onNameBlur}
                className={cn(
                  "min-w-0 flex-1 rounded-[7px] border bg-background px-2.5 py-1.5 text-sm font-semibold text-foreground placeholder:font-normal placeholder:text-muted-foreground/70 focus:outline-none focus:ring-2 focus:ring-accent/50",
                  error ? "border-destructive" : "border-border"
                )}
              />
              </>
            )}
          </div>
          <div className="hidden items-center gap-1.5 sm:flex">
            <Pill>{agentType || "opencode"}</Pill>
            <Pill>{mode || "persistent"}</Pill>
          </div>
        </div>
        {error && <p role="alert" className="flex items-center gap-1 pt-1 text-[11.5px] text-red-400 sm:pl-[166px]"><X className="h-[11px] w-[11px]" /> {error}</p>}
      </div>
      {headerAction && <div className="absolute right-12 top-[10px] z-[70]">{headerAction}</div>}

      {/* Desktop: tabs across the top */}
      <nav className="mt-1 hidden gap-1 border-b border-border px-5 pb-3 pt-3.5 sm:flex" aria-label="Instance setup steps">
        {steps.map((step, index) => {
          const status = stepStatus[index];
          const marker = stepMarker({ index, activeIndex: stepIndex, status, editing });
          return (
            <button
              key={step.id}
              type="button"
              onClick={() => onStepChange(step.id)}
              aria-current={marker === "active" ? "step" : undefined}
              className={cn(
                "relative flex min-w-0 flex-1 items-center gap-2 border-b-2 px-2 pb-2 pt-1.5 text-left transition-colors",
                marker === "active" ? "border-accent text-accent" : "border-transparent text-muted-foreground hover:text-foreground"
              )}
            >
              <span
                className={cn(
                  "grid h-[22px] w-[22px] shrink-0 place-items-center rounded-full border text-[11px] font-bold",
                  marker === "active" && "border-transparent bg-accent text-accent-foreground",
                  marker === "done" && "border-emerald-500/60 text-emerald-400",
                  marker === "todo" && "border-border"
                )}
              >
                {marker === "done" ? <Check className="h-3 w-3" strokeWidth={3} /> : index + 1}
              </span>
              <span className="min-w-0">
                <span className="block truncate text-[13px] font-semibold leading-tight">{step.label}</span>
                <span className="block truncate text-[11px] font-normal text-muted-foreground">{step.sub}</span>
              </span>
              {status === "error" && <span className="absolute left-6 top-[3px] h-2 w-2 rounded-full bg-red-500 ring-2 ring-card" title="Needs fixing before Create" />}
              {status === "warning" && <span className="absolute left-6 top-[3px] h-2 w-2 rounded-full bg-amber-500 ring-2 ring-card" title="Warning" />}
              {!status && stepChanged[index] && <span className="absolute left-6 top-[3px] h-2 w-2 rounded-full bg-sky-500 ring-2 ring-card" title="Changed" />}
            </button>
          );
        })}
      </nav>

      {/* Narrow: Step n/6, a jump menu and dots */}
      <div className="mt-2 flex items-center gap-2 border-b border-border px-4 pb-2.5 sm:hidden">
        <span className="min-w-0 text-[13px] font-bold leading-tight">Step {stepIndex + 1}/{steps.length} · {steps[stepIndex].label}</span>
        <select
          value={steps[stepIndex].id}
          onChange={(event) => onStepChange(event.target.value)}
          className="ml-auto w-auto rounded-[7px] border border-border bg-background px-2 py-0.5 text-xs"
          aria-label="Choose setup step"
        >
          {steps.map((step, i) => (
            <option key={step.id} value={step.id}>
              {i + 1}. {step.label}{stepStatus[i] === "error" ? " (needs fixing)" : stepStatus[i] === "warning" ? " (warning)" : ""}
            </option>
          ))}
        </select>
        <div className="flex shrink-0 items-center gap-1" aria-hidden="true">
          {steps.map((step, i) => (
            <span
              key={step.id}
              className={cn(
                "h-1.5 w-1.5 rounded-full",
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
