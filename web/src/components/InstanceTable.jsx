import React, { useState } from "react";
import { Pencil, Trash2, ExternalLink, KeyRound, Check, FileText, Archive, PencilRuler } from "lucide-react";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Button } from "./ui/button";
import { PhaseBadge, TaskBadge } from "./ui/badge";
import { stepSummary } from "./InstanceStatus";
import { RestartBadge } from "./RestartDialog";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { Input } from "./ui/input";
import { Field } from "./ui/label";
import { api } from "../lib/api";

// All agent types with AgentProfile.ConfigHomePath set -- see agents.go.
// Only offered for persistent-mode instances (task-mode has emptyDir).
const CONFIG_SAVEABLE_AGENT_TYPES = new Set(["opencode", "claude", "codex"]);

export function InstanceTable({ instances, loading, error, onEdit, onDelete, onViewTaskOutput, onRestart }) {
  if (error) {
    return <p className="text-sm text-destructive px-4 py-6">Failed to load: {error}</p>;
  }
  if (loading) {
    return <p className="text-sm text-muted-foreground px-4 py-6">Loading…</p>;
  }
  if (instances.length === 0) {
    return <p className="text-sm text-muted-foreground px-4 py-6">No instances yet.</p>;
  }

  return (
    <Table>
      <Thead>
        <Tr>
          <Th>Name</Th>
          <Th>Agent</Th>
          <Th>Phase</Th>
          <Th>Image</Th>
          <Th>URL</Th>
          <Th>IDE</Th>
          <Th>Browser</Th>
          <Th>Terminal</Th>
          <Th></Th>
        </Tr>
      </Thead>
      <Tbody>
        {instances.map((inst) => (
          <InstanceRow
            key={inst.spec.name}
            inst={inst}
            onEdit={onEdit}
            onDelete={onDelete}
            onViewTaskOutput={onViewTaskOutput}
            onRestart={onRestart}
          />
        ))}
      </Tbody>
    </Table>
  );
}

function InstanceRow({ inst, onEdit, onDelete, onViewTaskOutput, onRestart }) {
  const image = `${inst.spec.imageRepository || ""}:${inst.spec.imageTag || ""}`;
  // Only ever fetched on click, never as part of loading this row/table --
  // see Provisioner.GetPasswords's doc comment on why this is the one
  // deliberate exception to "a password never round-trips back out of
  // this dashboard". "copied"/"copyError" are transient, local to this
  // row, and reset on the next click rather than lingering.
  const [copying, setCopying] = useState(false);
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState("");
  const [saveConfigOpen, setSaveConfigOpen] = useState(false);
  const [saveConfigName, setSaveConfigName] = useState("");
  const [savingConfig, setSavingConfig] = useState(false);
  const [saveConfigError, setSaveConfigError] = useState("");

  function openSaveConfig() {
    setSaveConfigName(inst.spec.name);
    setSaveConfigError("");
    setSaveConfigOpen(true);
  }

  async function handleSaveConfig(ev) {
    ev.preventDefault();
    setSavingConfig(true);
    setSaveConfigError("");
    try {
      await api.saveInstanceConfig(inst.spec.name, saveConfigName);
      setSaveConfigOpen(false);
    } catch (err) {
      setSaveConfigError(err.message);
    } finally {
      setSavingConfig(false);
    }
  }

  async function handleCopyPassword() {
    setCopyError("");
    setCopying(true);
    try {
      const pw = await api.getInstancePasswords(inst.spec.name);
      await navigator.clipboard.writeText(pw.serverPassword || "");
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      setCopyError(err.message);
    } finally {
      setCopying(false);
    }
  }

  return (
    <Tr>
      <Td className="font-medium">
        {inst.spec.name}
        {inst.spec.namespace && (
          <div className="whitespace-nowrap font-mono text-xs font-normal text-muted-foreground">{inst.spec.namespace}</div>
        )}
      </Td>
      <Td className="text-muted-foreground">{inst.spec.agentType || "opencode"}</Td>
      <Td>
        <div className="flex flex-wrap items-center gap-1.5">
          {inst.spec.mode === "task" && (
            <TaskBadge phase={inst.phase} taskCompletedAt={inst.taskCompletedAt} />
          )}
          <PhaseBadge phase={inst.phase} title={[inst.message, stepSummary(inst)].filter(Boolean).join("\n")} />
          <RestartBadge inst={inst} onRestart={onRestart} />
          {inst.skillsOutdated && inst.skillsOutdated.length > 0 && (
            <SkillsOutdatedBadge outdated={inst.skillsOutdated} />
          )}
        </div>
      </Td>
      <Td className="font-mono text-xs text-muted-foreground">{image}</Td>
      <Td>
        <LinkOrDash href={inst.url} />
      </Td>
      <Td>
        <LinkOrDash href={inst.codeServerUrl} />
      </Td>
      <Td>
        <LinkOrDash href={inst.browserUrl} />
      </Td>
      <Td>
        <LinkOrDash href={inst.opencodeTerminalUrl} />
      </Td>
      <Td className="text-right whitespace-nowrap">
        {copyError && <span className="mr-2 text-xs text-destructive">{copyError}</span>}
        {inst.spec.mode === "task" ? (
          <Button variant="secondary" size="sm" onClick={() => onViewTaskOutput(inst)}>
            <FileText className="h-3.5 w-3.5" /> View output
          </Button>
        ) : (
          <Button
            variant="secondary"
            size="sm"
            title="Copy this instance's web UI / terminal password to the clipboard. Username: admin"
            onClick={handleCopyPassword}
            disabled={copying}
          >
            {copied ? <Check className="h-3.5 w-3.5" /> : <KeyRound className="h-3.5 w-3.5" />}
            {copied ? "Copied" : "Copy password"}
          </Button>
        )}
        {CONFIG_SAVEABLE_AGENT_TYPES.has(inst.spec.agentType) && inst.spec.mode !== "task" && (
          <Button
            variant="secondary"
            size="sm"
            className="ml-2"
            title={inst.spec.agentType === "opencode"
              ? "Save this instance's config (agents, commands, plugins, themes) so a future instance can restore it -- does not include login or session history"
              : "Save this instance's login + session history so a future instance can restore it"}
            onClick={openSaveConfig}
          >
            <Archive className="h-3.5 w-3.5" /> Save config
          </Button>
        )}
        <Button variant="secondary" size="sm" className="ml-2" onClick={() => onEdit(inst)}>
          <Pencil className="h-3.5 w-3.5" /> Edit
        </Button>
        <Button variant="danger" size="sm" className="ml-2" onClick={() => onDelete(inst.spec.name)}>
          <Trash2 className="h-3.5 w-3.5" /> Delete
        </Button>
      </Td>

      <Dialog open={saveConfigOpen} onOpenChange={setSaveConfigOpen}>
        <DialogContent>
          <DialogHeader title={`Save ${inst.spec.name}'s config`} />
          <form onSubmit={handleSaveConfig}>
            <DialogBody>
              <p className="text-xs text-muted-foreground mb-2">
                Saves this instance's current login + session history so a brand-new instance can restore it
                later, via the create-instance dialog. Doesn't affect this instance itself.
              </p>
              <Field label="Saved config name">
                <Input
                  required
                  pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?"
                  maxLength={63}
                  value={saveConfigName}
                  onChange={(e) => setSaveConfigName(e.target.value)}
                />
              </Field>
              {saveConfigError && <p className="text-sm text-destructive mb-2">{saveConfigError}</p>}
            </DialogBody>
            <DialogFooter>
              <Button type="button" variant="secondary" onClick={() => setSaveConfigOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" disabled={savingConfig}>
                {savingConfig ? "Saving…" : "Save"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </Tr>
  );
}

function LinkOrDash({ href }) {
  if (!href) return <span className="text-muted-foreground">—</span>;
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener"
      className="inline-flex items-center gap-1 text-accent hover:underline"
    >
      {href} <ExternalLink className="h-3 w-3" />
    </a>
  );
}

// SkillsOutdatedBadge: shown when one or more attached custom skills have
// been updated in the library and the instance needs an update to apply them.
// Purple/violet to distinguish from the amber "Restart pending" badge.
export function SkillsOutdatedBadge({ outdated }) {
  return (
    <span
      className="inline-flex items-center gap-1 whitespace-nowrap rounded-full bg-[#2e1065] text-[#c084fc] font-medium px-2.5 py-0.5 text-xs"
      title={`Outdated skills: ${outdated.join(", ")}`}
    >
      <PencilRuler className="h-3 w-3" /> Skills outdated
    </span>
  );
}
