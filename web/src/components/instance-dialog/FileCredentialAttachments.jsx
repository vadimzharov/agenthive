import React from "react";
import { Button } from "../ui/button";

export function FileCredentialAttachments({ credentials = [], selectedIds = [], credentialRefs = [], onChange }) {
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
    onChange(next.map((id) => credentials.find((item) => item.id === id) || { id, name: id }));
  }
  return <section className="mt-5">
    <div className="mb-2 flex items-center justify-between"><b className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">Files · {selectedIds.length}</b></div>
    <div className="space-y-2">
      {attached.map((file) => <div key={file.id} className="flex items-center justify-between rounded-lg border border-border px-3 py-2 text-sm">
        <div title={file.description || undefined}><b>{file.name}</b><div className={file.state === "deleted" ? "text-xs text-destructive" : "text-xs text-muted-foreground"}>{file.state === "deleted" ? "Deleted. Remove it to save." : file.state === "notShared" ? "No longer shared with you. It stays attached; remove it to detach." : file.fileName ? `${file.fileName} · /etc/agenthive/files/${file.fileName}` : "Credential unavailable"}{file.envVar ? ` · ${file.envVar}` : ""}{file.description ? ` · ${file.description}` : ""}</div></div>
        <Button type="button" variant="secondary" size="sm" onClick={() => toggle(file)}>Remove</Button>
      </div>)}
    </div>
    {credentials.filter((c) => !selectedIds.includes(c.id)).length > 0 && <div className="mt-2 flex flex-wrap gap-2">{credentials.filter((c) => !selectedIds.includes(c.id)).map((c) => <Button type="button" variant="secondary" size="sm" key={c.id} title={c.description || undefined} onClick={() => toggle(c)}>Add {c.name}{c.description ? ` · ${c.description}` : ""}</Button>)}</div>}
    {!credentials.length && !selectedIds.length && <p className="text-xs text-muted-foreground">Create a file credential in the Credentials page to attach it here.</p>}
  </section>;
}
