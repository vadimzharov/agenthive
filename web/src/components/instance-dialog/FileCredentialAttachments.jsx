import React, { useState } from "react";
import { Button } from "../ui/button";
import { ResourceCheckboxPicker } from "./ResourceCheckboxPicker";

const MAX_FILE_CREDENTIALS = 5;

export function FileCredentialAttachments({ credentials = [], selectedIds = [], credentialRefs = [], onChange }) {
  const [pickerOpen, setPickerOpen] = useState(false);
  const attached = selectedIds.map((id) => {
    const ref = credentialRefs.find((item) => item.kind === "file" && item.id === id);
    const credential = credentials.find((item) => item.id === id);
    const state = ref?.state || (credential ? "available" : "deleted");
    return { ...(credential || {}), id, name: ref?.name || credential?.name || id, state };
  });

  function toggle(credential) {
    const next = selectedIds.includes(credential.id)
      ? selectedIds.filter((id) => id !== credential.id)
      : [...selectedIds, credential.id];
    onChange(next.map((id) => credentials.find((item) => item.id === id) || { id, name: attached.find((item) => item.id === id)?.name || id }));
  }

  return <section className="mt-5">
    <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
      <b className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">Files · {selectedIds.length}</b>
      <Button type="button" variant="secondary" size="sm" onClick={() => setPickerOpen(true)}>Add file</Button>
    </div>
    <p className="mb-2 text-xs text-muted-foreground">Attach up to {MAX_FILE_CREDENTIALS} files.</p>
    <div className="space-y-2">
      {attached.map((file) => <div key={file.id} className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border px-3 py-2 text-sm">
        <div className="min-w-0" title={file.description || undefined}>
          <b>{file.name}</b>
          <div className={file.state === "deleted" ? "text-xs text-destructive" : "text-xs text-muted-foreground"}>
            {file.state === "deleted" ? "Deleted. Remove it to save." : file.state === "notShared" ? "No longer shared with you. It stays attached; remove it to detach." : file.fileName ? `${file.fileName} · /etc/agenthive/files/${file.fileName}` : "Credential unavailable"}
            {file.envVar ? ` · ${file.envVar}` : ""}{file.description ? ` · ${file.description}` : ""}
          </div>
        </div>
        <Button type="button" variant="secondary" size="sm" onClick={() => toggle(file)}>Remove</Button>
      </div>)}
    </div>
    {!credentials.length && !selectedIds.length && <p className="mt-2 text-xs text-muted-foreground">Create a file credential in the Credentials page to attach it here.</p>}
    <ResourceCheckboxPicker
      open={pickerOpen}
      onOpenChange={setPickerOpen}
      title="Add files"
      items={credentials}
      selectedIds={selectedIds}
      onToggle={toggle}
      getSearchText={(credential) => `${credential.name} ${credential.fileName || ""} ${credential.envVar || ""} ${credential.description || ""} ${credential.owner || ""}`}
      searchPlaceholder="Search files…"
      limit={MAX_FILE_CREDENTIALS}
      limitLabel={`Up to ${MAX_FILE_CREDENTIALS} files · ${selectedIds.length} attached`}
      renderDetails={(file) => <>
        {file.fileName && <p className="mt-0.5 truncate text-xs text-muted-foreground font-mono">{file.fileName}</p>}
        {file.envVar && <p className="mt-0.5 truncate text-xs text-muted-foreground font-mono">{file.envVar}</p>}
        {file.description && <p className="mt-0.5 truncate text-xs text-muted-foreground" title={file.description}>{file.description}</p>}
      </>}
    />
  </section>;
}
