import React, { useEffect, useMemo, useRef, useState } from "react";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { getMaxUploadBytes, uploadFiles } from "../lib/upload";
import { cleanSubpath, previewUploadPath, quoteTerminalPath, uploadsDirectory } from "../lib/fileUploadUtils";

const destinations = [
  ["uploads", "Uploads", "", "Fast terminal drop folder"],
  ["workspace", "Workspace", "/workspace", "Workspace volume; repo folders are suggested below"],
  ["config", "Config", "", "Included in saved configs"],
  ["tmp", "Temp", "/tmp", "Cleared on restart"],
];

export function FilesPage({ instance, onInsert }) {
  const id = instance.spec.id;
  const uploadsPath = uploadsDirectory(instance.spec.agentType);
  const configPath = ({ claude: "/home/claude/.claude", codex: "/home/codex/.codex", opencode: "/home/opencode/.config/opencode" })[instance.spec.agentType] || "";
  const [dest, setDest] = useState(() => localStorage.getItem(`agenthive-files:${id}:dest`) || "uploads");
  // The subfolder is remembered per destination: a repo folder typed for
  // Workspace must not silently carry over to Config or Temp.
  const folderKey = (d) => `agenthive-files:${id}:subpath:${d}`;
  const [folder, setFolder] = useState(() => localStorage.getItem(folderKey(dest)) || "");
  const [files, setFiles] = useState([]);
  const [limit, setLimit] = useState(null);
  const [dragging, setDragging] = useState(false);
  const fileInput = useRef(null);
  const cleanFolder = useMemo(() => { try { return cleanSubpath(folder); } catch { return null; } }, [folder]);
  const repoSuggestions = [...new Set((instance.cloneTargets || []).map((target) => {
    const path = String(target.path || "").replace(/\/+$/, "");
    return path.startsWith("/workspace/") ? path.slice("/workspace/".length) : "";
  }).filter(Boolean))];
  useEffect(() => { getMaxUploadBytes().then(setLimit).catch(() => {}); }, []);
  useEffect(() => { localStorage.setItem(`agenthive-files:${id}:dest`, dest); }, [id, dest]);
  useEffect(() => { localStorage.setItem(folderKey(dest), folder); }, [id, dest, folder]);
  const chooseDest = (value) => {
    if (value === dest) return;
    setDest(value);
    setFolder(localStorage.getItem(folderKey(value)) || "");
  };

  async function addFiles(fileList) {
    const batch = Array.from(fileList || []);
    if (!batch.length) return;
    if (batch.length > 10) { setFiles([{ name: "Batch", size: 0, error: "Upload at most 10 files at a time." }, ...files]); return; }
    const rows = batch.map((file) => ({ id: crypto.randomUUID(), file, name: file.name, size: file.size, progress: 0, status: "queued" }));
    setFiles((current) => [...current, ...rows]);
    for (const row of rows) {
      if (dest === "config" && row.size > 5 * 1024 * 1024) setFiles((current) => current.map((item) => item === row ? { ...item, status: "confirm" } : item));
      else await send(row, false);
    }
  }
  async function send(row, overwrite) {
    if (limit && row.size > limit) {
      setFiles((cur) => cur.map((item) => item.id === row.id ? { ...item, status: "error", error: `${item.name} exceeds this AgentHive's upload limit.` } : item)); return;
    }
    if (cleanFolder === null) {
      setFiles((cur) => cur.map((item) => item.id === row.id ? { ...item, status: "error", error: "That folder path is not allowed." } : item)); return;
    }
    setFiles((cur) => cur.map((item) => item.id === row.id ? { ...item, status: "uploading", error: "" } : item));
    try {
      const [result] = await uploadFiles(id, [row.file], (p) => setFiles((cur) => cur.map((item) => item.id === row.id ? { ...item, progress: p.fraction } : item)), { maxBytes: limit, dest, subpath: dest === "uploads" ? "" : cleanFolder, overwrite });
      setFiles((cur) => cur.map((item) => item.id === row.id ? { ...item, status: "done", path: result.path, progress: 1 } : item));
    } catch (error) {
      setFiles((cur) => cur.map((item) => item.id === row.id ? { ...item, status: error.status === 409 ? "exists" : "error", path: error.path, error: error.message } : item));
    }
  }
  const preview = previewUploadPath(dest, cleanFolder || "", "<file>", configPath, uploadsPath);
  if (instance.phase !== "Running") return <div className="max-w-xl mx-auto px-8 py-8"><p className="text-sm text-muted-foreground">Not ready yet (phase: {instance.phase}{instance.message ? ` — ${instance.message}` : ""}). Files will be available once the pod is running.</p></div>;
  return <div className="h-full overflow-auto p-6 space-y-5">
    <p className="text-sm text-muted-foreground">Choose where files should be available to this agent.</p>
    <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 gap-3">
      {destinations.map(([value, label, root, note]) => <button key={value} type="button" onClick={() => chooseDest(value)} className={`min-w-0 rounded-lg border p-4 text-left ${dest === value ? "border-primary bg-primary/5" : "border-border"}`}>
        <span className="flex gap-2 items-center font-medium"><input type="radio" checked={dest === value} readOnly />{label}</span>
        <span className="mt-2 block min-w-0 break-all font-mono text-xs text-muted-foreground">{value === "config" ? configPath : value === "uploads" ? uploadsPath : root}</span>
        <span className={`mt-1 block break-words text-xs ${value === "config" ? "text-amber-400" : "text-muted-foreground"}`}>{note}</span>
      </button>)}
    </div>
    <div className="max-w-2xl space-y-2">
      <label className="text-sm font-medium" htmlFor="files-subfolder">Subfolder</label>
      <Input id="files-subfolder" disabled={dest === "uploads"} value={folder} onChange={(e) => setFolder(e.target.value)} placeholder={dest === "uploads" ? "Uploads is a flat folder" : "e.g. my-repo/testdata"} list={dest === "workspace" ? "repo-folders" : undefined} />
      <datalist id="repo-folders">{repoSuggestions.map((item) => <option key={item} value={item} />)}</datalist>
      <p className="text-xs text-muted-foreground">{cleanFolder === null ? "Invalid folder path" : `→ ${preview}`}</p>
    </div>
    <div tabIndex={0} onDragOver={(e) => { e.preventDefault(); setDragging(true); }} onDragLeave={() => setDragging(false)} onDrop={(e) => { e.preventDefault(); setDragging(false); void addFiles(e.dataTransfer.files); }} onPaste={(e) => { const pasted = e.clipboardData.files; if (pasted?.length) { e.preventDefault(); void addFiles(pasted); } }} className={`max-w-3xl rounded-xl border-2 border-dashed p-8 text-center focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary ${dragging ? "border-primary bg-primary/5" : "border-border"}`}>
      <p className="mb-3 text-sm">Drop or paste files here</p><Button variant="secondary" onClick={() => fileInput.current?.click()}>Choose files</Button><input ref={fileInput} hidden type="file" multiple onChange={(e) => { void addFiles(e.target.files); e.target.value = ""; }} />
    </div>
    {dest === "config" && files.some((f) => f.size > 5 * 1024 * 1024) && <p className="text-sm text-amber-400">Large files in Config are included in saved configs and can affect agent behavior. Confirm each upload before proceeding.</p>}
    <ul className="max-w-4xl divide-y divide-border">{files.map((file, index) => <li key={`${file.name}-${index}`} className="py-3 flex flex-wrap items-center gap-3 text-sm">
      <span className="min-w-48 flex-1 truncate">{file.name} <span className="text-xs text-muted-foreground">{(file.size / 1048576).toFixed(2)} MiB</span></span>
      {file.status === "uploading" && <progress className="w-36" value={file.progress} max="1" />}
      {file.status === "confirm" && <><span className="text-amber-400">Included in saved configs; may affect agent behavior.</span><Button size="sm" variant="secondary" onClick={() => send(file, false)}>Upload anyway</Button><Button size="sm" variant="ghost" onClick={() => setFiles((cur) => cur.filter((item) => item.id !== file.id))}>Cancel</Button></>}
      {file.status === "done" && <><code className="truncate text-xs">{file.path}</code><Button size="sm" variant="ghost" onClick={() => navigator.clipboard?.writeText(file.path)}>Copy path</Button><Button size="sm" variant="ghost" onClick={() => onInsert?.(quoteTerminalPath(file.path))}>Insert into terminal</Button></>}
      {file.status === "exists" && <><span className="text-amber-400">Already exists</span><Button size="sm" variant="secondary" onClick={() => send(file, true)}>Overwrite</Button><Button size="sm" variant="ghost" onClick={() => setFiles((cur) => cur.filter((item) => item.id !== file.id))}>Skip</Button></>}
      {file.status === "error" && <span className="text-destructive">{file.error}</span>}
    </li>)}</ul>
  </div>;
}
