import React, { useEffect, useState } from "react";
import { Loader2, GitBranch } from "lucide-react";
import { Button } from "./ui/button";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { Textarea, Input } from "./ui/input";
import { Field } from "./ui/label";
import { Select, SelectTrigger, SelectValue, SelectContent, SelectItem } from "./ui/select";
import { Checkbox } from "./ui/checkbox";
import { api } from "../lib/api";
import { MAX_INSTRUCTIONS, TIMEOUT_OPTIONS, DEFAULT_TIMEOUT, validateInstructions } from "../lib/taskHelpers";
import { buildAutoContinue, longestRun, validateMaxRounds, agentSupportsAutoContinue, prefillAutoContinue, AUTO_CONTINUE_DEFAULT } from "../lib/autoContinue";

// RunTaskDialog: submit a new task to a persistent agent.
export function RunTaskDialog({ open, onOpenChange, instance, onTaskStarted, repositories, prefillTask, definition }) {
  const [instructions, setInstructions] = useState("");
  const [workdir, setWorkdir] = useState("");
  const [timeoutSeconds, setTimeoutSeconds] = useState(DEFAULT_TIMEOUT);
  const [repos, setRepos] = useState([]);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [showRepos, setShowRepos] = useState(false);
  const [selectedRepoIds, setSelectedRepoIds] = useState([]);
  const [autoContinueEnabled, setAutoContinueEnabled] = useState(false);
  const [maxRounds, setMaxRounds] = useState(AUTO_CONTINUE_DEFAULT);
  const [maxRoundsError, setMaxRoundsError] = useState("");

  const supportsAutoContinue = agentSupportsAutoContinue(definition);
  const autoContinue = autoContinueEnabled && supportsAutoContinue;

  const instanceId = instance?.spec.id;
  const instanceRepos = instance?.spec.repos || [];

  // Reset form on open, prefill from task if provided.
  useEffect(() => {
    if (!open) return;
    setError("");
    setMaxRoundsError("");
    if (prefillTask) {
      setInstructions(prefillTask.continueTask ? "" : (prefillTask.preview || ""));
      setWorkdir(prefillTask.workdir || "");
      setTimeoutSeconds(prefillTask.timeoutSeconds || DEFAULT_TIMEOUT);
      const prefill = prefillAutoContinue(prefillTask);
      setAutoContinueEnabled(prefill.enabled);
      setMaxRounds(prefill.maxRounds);
    } else {
      setInstructions("");
      setWorkdir("");
      setTimeoutSeconds(DEFAULT_TIMEOUT);
      setAutoContinueEnabled(false);
      setMaxRounds(AUTO_CONTINUE_DEFAULT);
    }
    setPending(false);
  }, [open]);
  const prefillTruncated = prefillTask && prefillTask.preview && prefillTask.preview.length > 2048 && prefillTask.preview.endsWith("…");
  const instructionBytes = new TextEncoder().encode(instructions).length;

  // Pre-check the agent's own repos.
  useEffect(() => {
    if (open && repositories) {
      setRepos(repositories);
      // Pre-select repos that the agent already has.
      const instanceRepoUrls = new Set(instanceRepos.map((r) => r.url));
      const preselected = repositories
        .filter((r) => instanceRepoUrls.has(r.url))
        .map((r) => r.id);
      setSelectedRepoIds(preselected);
    }
  }, [open, repositories]);

  function handleInstructionsChange(e) {
    setInstructions(e.target.value);
  }

  function handleRepoToggle(repoId) {
    setSelectedRepoIds((prev) =>
      prev.includes(repoId) ? prev.filter((id) => id !== repoId) : [...prev, repoId]
    );
  }

  async function handleSubmit(e) {
    e.preventDefault();
    setError("");

    const instrError = validateInstructions(instructions);
    if (instrError) {
      setError(instrError);
      return;
    }

    if (!instructions.trim()) {
      setError("Instructions are required.");
      return;
    }

    // Validate maxRounds when auto-continue is enabled.
    if (autoContinue) {
      const mrError = validateMaxRounds(maxRounds);
      if (mrError) {
        setMaxRoundsError(mrError);
        return;
      }
    }

    setPending(true);
    try {
      const payload = {
        instructions: instructions.trim(),
        timeoutSeconds,
      };
      if (prefillTask?.continueTask) payload.continueTask = prefillTask.id;

      // Add repos if selected.
      const selectedRepos = repos.filter((r) => selectedRepoIds.includes(r.id));
      if (selectedRepos.length > 0) {
        payload.repos = selectedRepos.map((r) => {
          const repo = { url: r.url };
          if (r.ref) repo.ref = r.ref;
          return repo;
        });
      }

      // Add workdir if provided.
      if (workdir.trim()) {
        payload.workdir = workdir.trim();
      }

      // Add autoContinue if enabled.
      const auto = buildAutoContinue(autoContinue, maxRounds);
      if (auto) {
        payload.autoContinue = auto;
      }

      await api.startTask(instanceId, payload);
      onOpenChange(false);
      // Reset form.
      setInstructions("");
      setWorkdir("");
      setTimeoutSeconds(DEFAULT_TIMEOUT);
      onTaskStarted?.();
    } catch (err) {
      setError(err.message || "Failed to start task");
    } finally {
      setPending(false);
    }
  }

  if (!instance) return null;

  return (
    <Dialog open={open} onOpenChange={(v) => !pending && onOpenChange(v)}>
      <DialogContent size="lg">
        <DialogHeader title={prefillTask?.continueTask ? `Continue task on "${instance.spec.name}"` : `Run task on "${instance.spec.name}"`} description="Submit a detached task that runs alongside the agent's interactive session." />
        <form onSubmit={handleSubmit} noValidate>
          <DialogBody>
            {prefillTask?.continueTask && <p className="text-xs text-muted-foreground mb-3">Continuing {prefillTask.id} {prefillTask.createdAt ? `(${new Date(prefillTask.createdAt).toLocaleString()})` : ""}: {(prefillTask.preview || "").split("\n")[0]}</p>}
            {prefillTruncated && (
              <p className="text-xs text-amber-400 mb-1">Only the first 2 KiB of the original instructions were kept; paste the rest.</p>
            )}
            <Field label="Instructions" required>
              <Textarea
                value={instructions}
                onChange={handleInstructionsChange}
                placeholder={prefillTask?.continueTask ? "What should the agent do next?" : "What should the agent do?"}
                rows={6}
                maxLength={MAX_INSTRUCTIONS + 1024}
                className="font-mono text-sm resize-y"
              />
              <div className="mt-1 text-[10px] text-muted-foreground text-right">
                {instructionBytes.toLocaleString()} / {MAX_INSTRUCTIONS.toLocaleString()} bytes
              </div>
            </Field>

            {/* Repos toggle */}
            <div className="mt-4">
              <button
                type="button"
                onClick={() => setShowRepos(!showRepos)}
                className="flex items-center gap-2 text-sm text-muted-foreground hover:text-foreground"
              >
                <GitBranch className="h-3.5 w-3.5" />
                {showRepos ? "Hide repositories" : "Add repositories…"}
              </button>

              {showRepos && (
                <div className="mt-2 space-y-1.5 max-h-40 overflow-y-auto rounded-md border border-border p-2">
                  {repos.length === 0 ? (
                    <p className="text-xs text-muted-foreground">No saved repositories. Add one in Repositories.</p>
                  ) : (
                    repos.map((repo) => (
                      <label key={repo.id} className="flex items-center gap-2 text-xs">
                        <Checkbox
                          checked={selectedRepoIds.includes(repo.id)}
                          onCheckedChange={() => handleRepoToggle(repo.id)}
                        />
                        <span className="truncate">{repo.url}</span>
                        {repo.ref && <span className="text-muted-foreground shrink-0">({repo.ref})</span>}
                      </label>
                    ))
                  )}
                </div>
              )}
            </div>

            <div className="mt-4 grid grid-cols-2 gap-4">
              <Field label="Working directory">
                <Input
                  value={workdir}
                  onChange={(e) => setWorkdir(e.target.value)}
                  placeholder="/workspace/tasks/&lt;id&gt; (default)"
                  className="font-mono text-sm"
                />
              </Field>
              <Field label="Timeout">
                <Select
                  value={String(timeoutSeconds)}
                  onValueChange={(v) => setTimeoutSeconds(Number(v))}
                >
                  <SelectTrigger className="text-sm">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {TIMEOUT_OPTIONS.map((opt) => (
                      <SelectItem key={opt.value} value={String(opt.value)}>
                        {opt.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
            </div>

            {/* Auto-continue option */}
            <div className="mt-4">
              <label className="flex items-center gap-2 text-sm">
                <Checkbox
                  checked={autoContinue}
                  onCheckedChange={(checked) => {
                    setAutoContinueEnabled(Boolean(checked));
                    setMaxRoundsError("");
                  }}
                  disabled={!supportsAutoContinue}
                />
                <span>Continue until the agent hands off</span>
              </label>
              {!supportsAutoContinue && (
                <p className="ml-6 mt-1 text-[10px] text-muted-foreground">
                  {definition ? "Not available: this agent type can't continue a session." : "Not available: this agent's definition isn't loaded or no longer exists."}
                </p>
              )}
              {autoContinue && (
                <div className="ml-6 mt-2 space-y-1.5">
                  <Field label="Maximum rounds">
                    <Input
                      type="number"
                      min={1}
                      max={20}
                      value={maxRounds}
                      onChange={(e) => {
                        setMaxRounds(e.target.value);
                        setMaxRoundsError("");
                      }}
                      className="font-mono text-sm w-24"
                    />
                    {maxRoundsError && <p className="text-[10px] text-destructive mt-0.5">{maxRoundsError}</p>}
                  </Field>
                  <p className="text-[10px] text-muted-foreground">
                    If a round ends without a handoff, AgentHive starts the next one in the same session. Every round uses tokens.{longestRun(maxRounds, timeoutSeconds) && ` Longest run: ${longestRun(maxRounds, timeoutSeconds)}.`}
                  </p>
                </div>
              )}
            </div>

            {error && <p className="mt-3 text-sm text-destructive">{error}</p>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={pending}>
              Cancel
            </Button>
            <Button type="submit" disabled={pending}>
              {pending ? <><Loader2 className="h-3.5 w-3.5 animate-spin" /> Starting…</> : (prefillTask?.continueTask ? "Continue task" : "Start task")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
