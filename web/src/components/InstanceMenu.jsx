import React, { useEffect, useState } from "react";
import { MoreVertical } from "lucide-react";
import { Button } from "./ui/button";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { Input } from "./ui/input";
import { Field } from "./ui/label";
import { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator } from "./ui/dropdown-menu";
import { SaveAsTemplateDialog } from "./templates/SaveAsTemplateDialog.jsx";
import { InstanceDialog } from "./InstanceDialog.jsx";
import { ProcessRestartDialog } from "./ProcessRestartDialog.jsx";
import { AgentBackupDialog } from "./AgentBackupDialog.jsx";
import { RestartDialog } from "./RestartDialog.jsx";
import { api } from "../lib/api.js";
import { dropdownMenuItems } from "../lib/rowActions.js";
import { effectiveOwner } from "../lib/owner.js";
import { loadOwnerSuggestions } from "../lib/ownerSuggestions.js";

// The Agents table and the agent page share this menu and its dialogs.
export function InstanceMenu({ instance, canEdit, showOwners, includeStartStop = false, user, authMode, onRunTask, onDelete, onTransferOwner, onStopOrStart, onRestartAgent, onNavigate, onRestoreFromBackup, onResetBuildCache }) {
  const menuItems = dropdownMenuItems(instance, canEdit, showOwners, { includeStartStop })
    .filter((item) => item.action !== "restoreFromBackup" || onRestoreFromBackup);
  const [saveConfigOpen, setSaveConfigOpen] = useState(false);
  const [backupOpen, setBackupOpen] = useState(false);
  const [saveConfigName, setSaveConfigName] = useState("");
  const [savingConfig, setSavingConfig] = useState(false);
  const [saveConfigError, setSaveConfigError] = useState("");
  const [transferOpen, setTransferOpen] = useState(false);
  const [transferOwner, setTransferOwner] = useState("");
  const [transferError, setTransferError] = useState("");
  const [ownerSuggestions, setOwnerSuggestions] = useState([]);
  const [transferring, setTransferring] = useState(false);
  const [saveAsTemplateOpen, setSaveAsTemplateOpen] = useState(false);
  const [createdTemplate, setCreatedTemplate] = useState(null);
  const [processRestartTarget, setProcessRestartTarget] = useState(null);
  const [restartFallbackTarget, setRestartFallbackTarget] = useState(null);
  const [restartFallbackReason, setRestartFallbackReason] = useState(null);

  useEffect(() => {
    if (!transferOpen) return;
    let active = true;
    loadOwnerSuggestions(api.listOwners).then((options) => {
      if (active) setOwnerSuggestions(options);
    });
    return () => { active = false; };
  }, [transferOpen]);

  function openSaveConfig() {
    setSaveConfigName(instance.spec.name);
    setSaveConfigError("");
    setSaveConfigOpen(true);
  }

  async function handleSaveConfig(event) {
    event.preventDefault();
    setSavingConfig(true);
    setSaveConfigError("");
    try {
      await api.saveInstanceConfig(instance.spec.id, saveConfigName);
      setSaveConfigOpen(false);
    } catch (error) {
      setSaveConfigError(error.message);
    } finally {
      setSavingConfig(false);
    }
  }

  async function handleTransfer(event) {
    event.preventDefault();
    setTransferError("");
    setTransferring(true);
    try {
      await onTransferOwner(instance.spec.id, transferOwner);
      setTransferOpen(false);
    } catch (error) {
      setTransferError(error.message);
    } finally {
      setTransferring(false);
    }
  }

  function handleAction(action) {
    switch (action) {
      case "runTask": onRunTask?.(instance); break;
      case "start":
      case "stop": onStopOrStart?.(action, instance); break;
      // Let the dropdown finish closing before mounting a modal (#1044).
      case "saveConfig": window.setTimeout(openSaveConfig, 0); break;
      case "backup": window.setTimeout(() => setBackupOpen(true), 0); break;
      case "saveAsTemplate": window.setTimeout(() => setSaveAsTemplateOpen(true), 0); break;
      case "changeOwner": window.setTimeout(() => { setTransferOwner(effectiveOwner(instance.spec.owner)); setTransferError(""); setTransferOpen(true); }, 0); break;
      case "delete": onDelete?.(instance.spec.id); break;
      case "restartAgent": window.setTimeout(() => setProcessRestartTarget(instance), 0); break;
      case "restoreFromBackup": window.setTimeout(() => onRestoreFromBackup?.(instance), 0); break;
    }
  }

  return <>
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" aria-label="More actions" title="More actions">
          <MoreVertical className="h-4 w-4" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {onResetBuildCache && instance.spec.capabilities?.buildkit != null && !instance.spec.stopped && !["Provisioning", "Updating", "Starting", "Stopping", "BackingUp", "Restoring", "NotDeployed"].includes(instance.phase) && !instance.spec.env?.some((item) => item.name === "BUILDKIT_HOST" && item.value) && <DropdownMenuItem onSelect={() => onResetBuildCache(instance)}>Reset build cache</DropdownMenuItem>}
        {menuItems.map((item, index) => item.separator
          ? <DropdownMenuSeparator key={index} />
          : <DropdownMenuItem key={index} destructive={item.destructive} disabled={item.disabled} disabledReason={item.disabledReason} onSelect={() => handleAction(item.action)}>{item.label}</DropdownMenuItem>)}
      </DropdownMenuContent>
    </DropdownMenu>

    <Dialog open={saveConfigOpen} onOpenChange={setSaveConfigOpen}>
      <DialogContent>
        <DialogHeader title={`Save ${instance.spec.name}'s config`} />
        <form onSubmit={handleSaveConfig}>
          <DialogBody>
            <p className="mb-2 text-xs text-muted-foreground">Saves this instance's current login + session history so a brand-new instance can restore it later, via the create-instance dialog. Doesn't affect this instance itself.</p>
            <Field label="Saved config name"><Input required pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?" maxLength={63} value={saveConfigName} onChange={(event) => setSaveConfigName(event.target.value)} /></Field>
            {saveConfigError && <p className="mb-2 text-sm text-destructive">{saveConfigError}</p>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => setSaveConfigOpen(false)}>Cancel</Button>
            <Button type="submit" disabled={savingConfig}>{savingConfig ? "Saving…" : "Save"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <SaveAsTemplateDialog open={saveAsTemplateOpen} onOpenChange={setSaveAsTemplateOpen} instanceId={instance.spec.id} user={user} onCreated={(template, openParameters) => openParameters && setCreatedTemplate(template)} />
    {createdTemplate && <InstanceDialog open onOpenChange={(next) => !next && setCreatedTemplate(null)} user={user} authMode={authMode} onNavigate={onNavigate} instance={{ spec: createdTemplate.instance }} templateMode={{ template: createdTemplate, initialStep: "parameters", onSaved: async (payload) => { const updated = await api.updateTemplate(createdTemplate.id, payload); setCreatedTemplate(null); return updated; } }} />}

    <Dialog open={transferOpen} onOpenChange={setTransferOpen}>
      <DialogContent>
        <DialogHeader title={`Change owner of ${instance.spec.name}`} />
        <form onSubmit={handleTransfer}>
          <DialogBody>
            <p className="mb-2 text-xs text-muted-foreground">Transfer this instance to another user. Use the format <code>local:username</code>, <code>jwt:issuer#sub</code>, or <code>none:</code> for unowned.</p>
            <Field label="New owner">
              <Input list={`owner-transfer-targets-${instance.spec.id}`} required value={transferOwner} onChange={(event) => { setTransferOwner(event.target.value); setTransferError(""); }} placeholder="local:bob" />
              <datalist id={`owner-transfer-targets-${instance.spec.id}`}>{ownerSuggestions.map((option) => <option key={option.subject} value={option.subject}>{option.label}</option>)}</datalist>
            </Field>
            {transferError && <p className="mb-2 text-sm text-destructive">{transferError}</p>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => setTransferOpen(false)}>Cancel</Button>
            <Button type="submit" disabled={transferring}>{transferring ? "Transferring…" : "Transfer"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>

    <AgentBackupDialog instance={instance} open={backupOpen} onOpenChange={(open) => { setBackupOpen(open); if (!open) onRestartAgent?.(instance); }} />
    <ProcessRestartDialog instance={processRestartTarget} onOpenChange={(open) => !open && setProcessRestartTarget(null)} onRestarted={() => { setProcessRestartTarget(null); onRestartAgent?.(instance); }} onFallbackRestart={(target, reason) => { setProcessRestartTarget(null); setRestartFallbackReason(reason); setRestartFallbackTarget(target); }} />
    <RestartDialog instance={restartFallbackTarget} onOpenChange={(open) => { if (!open) setRestartFallbackTarget(null); setRestartFallbackReason(null); }} onRestarted={() => { setRestartFallbackTarget(null); setRestartFallbackReason(null); onRestartAgent?.(instance); }} fallbackReason={restartFallbackReason} />
  </>;
}
