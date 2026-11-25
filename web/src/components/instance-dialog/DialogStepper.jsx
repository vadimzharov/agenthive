import React from "react";
import { Input } from "../ui/input";
import { cn } from "../../lib/utils";

export const DIALOG_STEPS = [
  { id: "agent", label: "Agent", sections: ["basics", "image", "storage", "llm", "opencodeJson"] },
  { id: "repositories", label: "Repositories", sections: ["repo"] },
  { id: "capabilities", label: "Capabilities", sections: ["ide", "browser", "terminal", "build", "sandbox"] },
  { id: "skills", label: "Skills", sections: ["customSkills"] },
  { id: "credentials", label: "Credentials", sections: ["secrets"] },
  { id: "review", label: "Review", sections: [] },
];

export function DialogStepper({ activeStep, onStepChange, name, onNameChange, editing, error, children }) {
  return (
    <>
      <div className="flex flex-col gap-3 border-b border-border px-6 py-4 sm:flex-row sm:items-center">
        <div className="flex min-w-0 flex-1 items-center gap-3">
          <h2 className="shrink-0 text-lg font-semibold">{editing ? "Edit agent" : "New agent"}</h2>
          <div className="min-w-0 flex-1">
            <Input
              aria-label="Agent name"
              required
              disabled={editing}
              pattern="[a-z0-9]([a-z0-9\\-]*[a-z0-9])?"
              maxLength={63}
              placeholder="Agent name"
              value={name}
              onChange={(event) => onNameChange(event.target.value)}
            />
            {error && <p className="mt-1 text-xs text-destructive">{error}</p>}
          </div>
        </div>
        <nav className="hidden shrink-0 items-center gap-1 sm:flex" aria-label="Instance setup steps">
          {DIALOG_STEPS.map((step, index) => (
            <button
              key={step.id}
              type="button"
              onClick={() => onStepChange(step.id)}
              aria-current={activeStep === step.id ? "step" : undefined}
              className={cn(
                "rounded-md px-2 py-1.5 text-xs font-medium transition-colors",
                activeStep === step.id ? "bg-accent/10 text-accent" : "text-muted-foreground hover:bg-muted hover:text-foreground"
              )}
            >
              <span className="mr-1 opacity-60">{index + 1}</span>{step.label}
            </button>
          ))}
        </nav>
        <div className="flex items-center gap-2 sm:hidden">
          <label className="text-xs text-muted-foreground" htmlFor="instance-step-select">Step</label>
          <select
            id="instance-step-select"
            value={activeStep}
            onChange={(event) => onStepChange(event.target.value)}
            className="min-w-0 flex-1 rounded-md border border-border bg-background px-2 py-1.5 text-sm"
          >
            {DIALOG_STEPS.map((step, index) => <option key={step.id} value={step.id}>{index + 1}/6 · {step.label}</option>)}
          </select>
        </div>
      </div>
      <div className="flex items-center justify-center gap-1 py-2 sm:hidden" aria-hidden="true">
        {DIALOG_STEPS.map((step) => (
          <span key={step.id} className={cn("h-1.5 w-5 rounded-full", activeStep === step.id ? "bg-accent" : "bg-muted-foreground/25")} />
        ))}
      </div>
      {children}
    </>
  );
}
