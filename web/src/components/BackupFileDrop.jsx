import React, { useRef, useState } from "react";
import { formatBackupBytes } from "../lib/agentBackup.js";

export function BackupFileDrop({ file, onFile }) {
  const inputRef = useRef(null);
  const [dragging, setDragging] = useState(false);
  function accept(files) {
    const selected = files?.[0];
    if (selected) onFile(selected);
  }
  function onKeyDown(event) {
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      inputRef.current?.click();
    }
  }
  return <div
    role="button"
    tabIndex={0}
    onClick={() => inputRef.current?.click()}
    onKeyDown={onKeyDown}
    onDragOver={(event) => { event.preventDefault(); setDragging(true); }}
    onDragLeave={() => setDragging(false)}
    onDrop={(event) => { event.preventDefault(); setDragging(false); accept(event.dataTransfer.files); }}
    className={`block cursor-pointer rounded-lg border border-dashed p-5 text-center text-sm text-muted-foreground ${dragging ? "border-primary bg-primary/10" : "border-border"}`}
  >
    {file ? `${file.name} · ${formatBackupBytes(file.size)}` : "Drop an agent backup file here, or choose a file"}
    <input ref={inputRef} className="sr-only" type="file" accept=".agent.tar.gz.age" onChange={(event) => accept(event.target.files)} />
  </div>;
}
