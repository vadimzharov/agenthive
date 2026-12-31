import React from "react";
import { X } from "lucide-react";
import { Input } from "../ui/input";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Field } from "../ui/label";
import { validateKeepHomeFolders, keepHomeFolderResolvedPath } from "./keepHomeFolders.js";

// Pre-made folder choices with descriptions.
const READY_MADE = [
  { folder: ".config", label: "~/.config", desc: "Tool settings, logins, plugins (XDG config home)" },
  { folder: ".local", label: "~/.local", desc: "Tool data, state and installed programs (XDG data/state/bin)" },
];

const MAX_CUSTOM = 4;

export function KeepHomeFolders({ value, onChange, editing, baseline = null, agentDefinition }) {
  const [newFolder, setNewFolder] = React.useState("");
  const [addError, setAddError] = React.useState("");
  const home = agentDefinition?.user?.home || "/home/<agent>";

  const readyMadeChecked = value.filter((f) => READY_MADE.some((rm) => rm.folder === f));
  const customFolders = value.filter((f) => !READY_MADE.some((rm) => rm.folder === f));
  const orig = baseline || [];

  function toggleReadyMade(folder, checked) {
    if (checked) {
      if (value.length > MAX_CUSTOM + READY_MADE.length) return;
      if (value.includes(folder)) return;
      onChange([...value, folder]);
    } else {
      onChange(value.filter((f) => f !== folder));
    }
  }

  function addCustom() {
    const trimmed = newFolder.trim();
    if (!trimmed) return;
    setAddError("");

    // Normalize: strip leading ~ or home path or dot, or trailing /
    let normalized = trimmed;
    if (normalized.startsWith(home + "/")) normalized = normalized.slice(home.length + 1);
    else if (normalized.startsWith("~/")) normalized = normalized.slice(2);
    else if (normalized.startsWith("/")) {
      // Reject absolute paths not under home
      if (!normalized.startsWith(home + "/")) {
        setAddError("Path must be under the agent's home folder.");
        return;
      }
      normalized = normalized.slice(home.length + 1);
    } else if (normalized.startsWith(".")) {
      normalized = normalized.slice(1);
    }
    // Strip trailing /
    normalized = normalized.replace(/\/+$/, "");

    const errors = validateKeepHomeFolders([...value, normalized], value.length >= MAX_CUSTOM + READY_MADE.length);
    if (errors.length > 0) {
      setAddError(errors[0]);
      return;
    }
    onChange([...value, normalized]);
    setNewFolder("");
  }

  function removeFolder(folder) {
    onChange(value.filter((f) => f !== folder));
  }

  return (
    <div className="space-y-2">
      <Field label="Folders to keep" hint="These folders survive a restart. Logins saved in them are kept too, and are part of agent backups. Folders only, not single files." />
      {READY_MADE.map((rm) => (
        <label key={rm.folder} className="flex items-start gap-2.5 text-sm">
          <Checkbox
            checked={readyMadeChecked.includes(rm.folder)}
            onCheckedChange={(checked) => toggleReadyMade(rm.folder, checked === true)}
          />
          <span>
            <code className="rounded bg-muted px-1 text-[12px]">{rm.label}</code>
            <span className="ml-1.5 text-xs text-muted-foreground">{rm.desc}</span>
          </span>
        </label>
      ))}

      {customFolders.map((folder) => (
        <div key={folder} className="flex items-center gap-2 text-sm">
          <span className="flex-1">
            <code className="rounded bg-muted px-1 text-[12px]">{keepHomeFolderResolvedPath(folder, home)}</code>
            {editing && !orig.includes(folder) && (
              <span className="ml-2 text-xs text-amber-400">(new)</span>
            )}
          </span>
          <Button type="button" variant="ghost" size="sm" onClick={() => removeFolder(folder)}>
            <X className="h-3.5 w-3.5" />
          </Button>
        </div>
      ))}

      {customFolders.length < MAX_CUSTOM && (
        <div className="flex items-center gap-2">
          <Input
            placeholder="~/.foo or .foo/"
            value={newFolder}
            onChange={(e) => { setNewFolder(e.target.value); setAddError(""); }}
            onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); addCustom(); } }}
            className="max-w-[200px]"
          />
          <Button type="button" variant="secondary" size="sm" onClick={addCustom}>
            Add folder
          </Button>
        </div>
      )}
      {addError && <p className="text-xs text-destructive">{addError}</p>}
      {editing && customFolders.some((f) => !orig.includes(f)) && (
        <p className="text-xs text-muted-foreground">Its current contents aren't copied. Copy what you need to /workspace first.</p>
      )}
      {editing && orig.some((f) => !value.includes(f)) && (
        <p className="text-xs text-muted-foreground">Removing a folder keeps its data on the volume. Add it back and the data returns.</p>
      )}
      <p className="text-xs text-muted-foreground">These folders survive a restart. <strong>Logins saved in them are kept too</strong>, and are part of agent backups. Folders only, not single files.</p>
    </div>
  );
}
