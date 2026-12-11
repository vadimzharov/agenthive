import React, { useEffect, useMemo, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { Card } from "../ui/card";
import { Table, Thead, Th, Tbody, Tr, Td } from "../ui/table";
import { Input, Textarea } from "../ui/input";
import { Button } from "../ui/button";
import { countAgentsWithToolboxImage } from "./toolboxUsage.js";

export function ToolboxImagesTable({ instances = [], onNavigate }) {
  const [images, setImages] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);
  const [builds, setBuilds] = useState([]);

  useEffect(() => {
    api.getHarnessToolImages().then(setImages).catch((err) => setError(err.message)).finally(() => setLoading(false));
    api.listImageBuilds().then(setBuilds).catch(() => {});
  }, []);

  function update(i, field, value) {
    setJustSaved(false);
    setImages((rows) => rows.map((r, idx) => idx === i ? { ...r, [field]: value } : r));
  }

  function addRow() {
    setJustSaved(false);
    setImages((rows) => [...rows, { name: "", repository: "", tag: "", description: "", isDefault: rows.length === 0 }]);
  }

  function removeRow(i) {
    setJustSaved(false);
    setImages((rows) => {
      const removedWasDefault = rows[i].isDefault;
      const next = rows.filter((_, idx) => idx !== i);
      if (removedWasDefault && next.length > 0 && !next.some((r) => r.isDefault)) next[0] = { ...next[0], isDefault: true };
      return next;
    });
  }

  function setDefault(i) {
    setJustSaved(false);
    setImages((rows) => rows.map((r, idx) => ({ ...r, isDefault: idx === i })));
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setHarnessToolImages(images.map((img) => ({ name: img.name.trim(), repository: img.repository.trim(), tag: img.tag.trim(), description: img.description?.trim() || "", isDefault: !!img.isDefault, sourceBuild: img.sourceBuild || "" })));
      setImages(saved);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <div>
      <p className="text-xs text-muted-foreground mb-3 leading-relaxed">
        Named agent-tools images, selectable on the New Instance dialog's Capabilities step (Toolbox → Configure).
      </p>
      {loading ? <p className="text-sm text-muted-foreground py-4">Loading…</p> : (
        <Card className="overflow-hidden">
          <Table>
            <Thead><Tr><Th>Name</Th><Th>Repository</Th><Th>Tag</Th><Th>Built by</Th><Th>Description (shown to owners)</Th><Th>Used by</Th><Th>Default</Th><Th></Th></Tr></Thead>
            <Tbody>
              {images.length === 0 ? <Tr><Td colSpan={8} className="text-muted-foreground">No agent tools images configured yet.</Td></Tr> : images.map((img, i) => (
                <Tr key={i}>
                  <Td><Input value={img.name} onChange={(event) => update(i, "name", event.target.value)} placeholder="Default" /></Td>
                  <Td><Input value={img.repository} onChange={(event) => update(i, "repository", event.target.value)} placeholder="registry.example.com/agent-tools" /></Td>
                  <Td><Input value={img.tag} onChange={(event) => update(i, "tag", event.target.value)} placeholder="v0.1.2" /></Td>
                  <Td>{img.sourceBuild ? (() => { const source = builds.find((build) => build.id === img.sourceBuild); return source ? <button className="text-accent hover:underline" onClick={() => onNavigate?.({ type: "image-build", id: source.id })}>built by {source.recipe}</button> : <span className="font-mono text-xs">{img.sourceBuild}</span>; })() : "—"}</Td>
                 <Td><Textarea rows={2} className="min-w-[200px] resize-y" value={img.description ?? img.comment ?? ""} onChange={(event) => update(i, "description", event.target.value)} placeholder="What&apos;s different about this one" /></Td>
                    <Td className="text-center">{countAgentsWithToolboxImage(img, instances) || "—"}</Td>
                    <Td className="text-center"><input type="radio" name="default-harness-tool-image" checked={!!img.isDefault} onChange={() => setDefault(i)} title="Use as the default agent tools image" /></Td>
                  <Td className="text-right"><Button variant="ghost" size="icon" onClick={() => removeRow(i)} title="Remove image"><Trash2 className="h-3.5 w-3.5" /></Button></Td>
                </Tr>
              ))}
            </Tbody>
          </Table>
          <div className="flex items-center justify-between gap-3 border-t border-border bg-muted/40 p-4">
            <Button variant="secondary" onClick={addRow}><Plus className="h-4 w-4" /> Add image</Button>
            <div className="flex items-center gap-2">
              {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
              {error && <span className="text-sm text-destructive">{error}</span>}
              <Button onClick={handleSave} disabled={saving}>{saving ? "Saving…" : "Save"}</Button>
            </div>
          </div>
        </Card>
      )}
    </div>
  );
}
