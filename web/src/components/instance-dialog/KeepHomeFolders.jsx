import React from "react";
import { X } from "lucide-react";
import { Input } from "../ui/input";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { normalizeKeepHomeFolder, validateKeepHomeFolders, keepHomeFolderResolvedPath, READY_MADE, MAX_CUSTOM } from "./keepHomeFolders.js";

// Pre-made folder choices with descriptions.
const READY_MADE_ITEMS = [
  { folder: ".config", label: "~/.config", desc: "Settings and logins of command-line tools" },
  { folder: ".local", label: "~/.local", desc: "Data and programs that tools install for the user" },
];

export function KeepHomeFolders({ value, onChange, editing, baseline = [], home }) {
  const [newFolder, setNewFolder] = React.useState("");
  const [addError, setAddError] = React.useState("");

  const readyMadeChecked = value.filter((f) => READY_MADE.includes(f));
  const customFolders = value.filter((f) => !READY_MADE.includes(f));

  function toggleReadyMade(folder, checked) {
    if (checked) {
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

    const result = normalizeKeepHomeFolder(trimmed, home);
    if (result.error) {
      setAddError(result.error);
      return;
    }

    const normalized = result.folder;
    const errors = validateKeepHomeFolders([...value, normalized]);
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

  const added = editing && value.some((f) => !baseline.includes(f));
  const removed = editing && baseline.some((f) => !value.includes(f));

  return (
    <div className="space-y-2">
      <div>
        <p className="text-sm font-medium text-foreground">Folders to keep</p>
        <p className="text-xs text-muted-foreground">These folders survive a restart. <strong>Logins saved in them are kept too</strong>, and are part of agent backups. Folders only, not single files.</p>
      </div>
      {READY_MADE_ITEMS.map((rm) => (
        <label key={rm.folder} className="flex items-center gap-2.5 text-sm">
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
          </span>
          <Button type="button" variant="ghost" size="sm" onClick={() => removeFolder(folder)} aria-label={`Remove ~/${folder}`}>
            <X className="h-3.5 w-3.5" />
          </Button>
        </div>
      ))}

      {customFolders.length < MAX_CUSTOM && (
        <div className="flex items-center gap-2">
          <Input
            aria-label="Another folder to keep"
            placeholder="~/.foo"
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
      {added && <p className="text-xs text-amber-300">An added folder starts empty after the restart. Its current contents aren't copied: copy what you need to <code>/workspace</code> first.</p>}
      {removed && <p className="text-xs text-muted-foreground">The data of a removed folder stays on the volume and comes back if you add the folder again.</p>}
    </div>
  );
}
