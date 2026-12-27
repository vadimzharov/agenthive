import React, { useEffect, useState } from "react";
import { KeyRound, Pencil, Plus, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { Card } from "../ui/card";
import { Table, Thead, Th, Tbody, Tr, Td } from "../ui/table";
import { Input, Textarea } from "../ui/input";
import { Button } from "../ui/button";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "../ui/dialog";
import { ConfirmDialog } from "../ui/confirm-dialog";
import { agentsWithToolboxImage, countAgentsWithToolboxImage, missingToolboxImages, followersOfToolboxImage, pinnedAgentsWithToolboxImage } from "./toolboxUsage.js";
import { MoveToolboxImageDialog } from "./MoveToolboxImageDialog";
import { agentCountLabel, defaultImageChangePrompt, toolboxMovePrompt } from "./toolboxMoveLogic.js";
import { PullCredentialSelect } from "../PullCredentialSelect";
import { addToolboxImage, deleteToolboxImageByID, normalizeToolboxImage, replaceToolboxImageByID, saveToolboxChange, setDefaultToolboxImageByID, toolboxImagePayload, validateToolboxImages } from "./toolboxCatalog.js";

const EMPTY_IMAGE = { name: "", repository: "", tag: "", description: "", pullCredential: "", tools: [], isDefault: false };

function ImageDialog({ image, followerCount = 0, onClose, onSave, onNavigate }) {
  const [form, setForm] = useState(() => image ? { ...image, toolsText: (image.tools || []).join(", ") } : { ...EMPTY_IMAGE, toolsText: "" });
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const update = (field, value) => setForm((current) => ({ ...current, [field]: value }));
  async function save(event) {
    event.preventDefault();
    const { toolsText, ...fields } = form;
    const value = normalizeToolboxImage({ ...fields, tools: toolsText });
    const validation = validateToolboxImages([{ ...value, isDefault: true }]);
    setError(validation);
    if (validation) return;
    setSaving(true);
    try { await onSave(value); onClose(); } catch (err) { setError(err.message); } finally { setSaving(false); }
  }
  return <Dialog open onOpenChange={(open) => !open && onClose()}>
    <DialogContent size="lg"><form onSubmit={save}>
      <DialogHeader title={image ? "Edit toolbox image" : "Add toolbox image"} description={`Configure the image and the tools it provides.${image ? ` ${agentCountLabel(followerCount)} ${followerCount === 1 ? "follows" : "follow"} this image.` : ""}`} />
      <DialogBody className="grid gap-4 pt-3">
        <label className="grid gap-1 text-sm font-medium">Name<Input className="font-sans" value={form.name} onChange={(e) => update("name", e.target.value)} autoFocus /></label>
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="grid gap-1 text-sm font-medium">Repository<Input className="font-mono" value={form.repository} onChange={(e) => update("repository", e.target.value)} placeholder="registry.example.com/agent-tools" /></label>
          <label className="grid gap-1 text-sm font-medium">Tag<Input className="font-mono" value={form.tag} onChange={(e) => update("tag", e.target.value)} placeholder="v0.1.2" /></label>
        </div>
        <PullCredentialSelect value={form.pullCredential || ""} onChange={(value) => update("pullCredential", value)} onCreateClick={onNavigate} />
        <label className="grid gap-1 text-sm font-medium">Description<Textarea className="font-sans" rows={3} value={form.description || ""} onChange={(e) => update("description", e.target.value)} /></label>
        <label className="grid gap-1 text-sm font-medium">Tools provided<Textarea className="font-sans" rows={2} value={form.toolsText} onChange={(e) => update("toolsText", e.target.value)} placeholder="Not declared (for example: git, jq, curl)" /><span className="text-xs font-normal text-muted-foreground">Comma-separated tool names.</span></label>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      </DialogBody>
      <DialogFooter><Button type="button" variant="secondary" onClick={onClose}>Cancel</Button><Button type="submit" disabled={saving}>{saving ? "Saving…" : "Save"}</Button></DialogFooter>
    </form></DialogContent>
  </Dialog>;
}

function imagePayload(images) {
  return images.map((image) => toolboxImagePayload(image));
}

const conflictMessage = "The toolbox catalog was changed in the meantime. Check the updated list and try again.";

async function loadCatalog() {
  const { images, etag } = await api.getHarnessToolImagesWithETag();
  return { images: images || [], etag };
}

export function ToolboxImagesTable({ instances = [], onNavigate }) {
  const [currentInstances, setCurrentInstances] = useState(instances);
  const [images, setImages] = useState([]);
  const [etag, setEtag] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [editing, setEditing] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const [moving, setMoving] = useState(null);

  useEffect(() => {
    loadCatalog().then(({ images, etag }) => { setImages(images); setEtag(etag); }).catch((err) => setError(err.message)).finally(() => setLoading(false));
  }, []);

  useEffect(() => setCurrentInstances(instances), [instances]);

  async function saveList(next, etagToUse) {
    setError("");
    const result = await saveToolboxChange({
      setHarnessToolImagesWithETag: api.setHarnessToolImagesWithETag,
      getHarnessToolImagesWithETag: api.getHarnessToolImagesWithETag,
      imagePayload: toolboxImagePayload,
      validateToolboxImages,
      images,
      etag: etagToUse,
      next,
      editingImageId: null,
    });
    if (result.outcome === "saved") {
      setImages(result.images);
      setEtag(result.etag);
      return result.images;
    }
    // conflict
    setImages(result.images);
    setEtag(result.etag);
    setError(conflictMessage);
    const err = new Error(conflictMessage);
    err.status = 412;
    throw err;
  }

  async function saveImage(image) {
    const editingImage = editing?.image;
    const previous = editingImage;
    const previousAgents = previous ? pinnedAgentsWithToolboxImage(previous, currentInstances) : [];
    const followers = previous ? followersOfToolboxImage(previous, currentInstances).length : 0;
    let next;
    if (editingImage?.id) {
      next = replaceToolboxImageByID(images, editingImage.id, image);
      if (next === null) {
        throw new Error(`The entry "${image.name}" was removed in the meantime.`);
      }
    } else {
      next = addToolboxImage(images, image);
    }
    setError("");
    const result = await saveToolboxChange({
      setHarnessToolImagesWithETag: api.setHarnessToolImagesWithETag,
      getHarnessToolImagesWithETag: api.getHarnessToolImagesWithETag,
      imagePayload: toolboxImagePayload,
      validateToolboxImages,
      images,
      etag,
      next,
      editingImageId: editingImage?.id || null,
    });
    if (result.outcome === "saved") {
      setImages(result.images);
      setEtag(result.etag);
      if (previous && (previous.repository !== image.repository || previous.tag !== image.tag) && previousAgents.length) {
        setMoving({ agents: previousAgents, target: image.name, sourceReference: `${previous.repository}:${previous.tag}`, prompt: toolboxMovePrompt(previousAgents.length, `${previous.repository}:${previous.tag}`, followers) });
      }
      return;
    }
    // conflict (412)
    setImages(result.images);
    setEtag(result.etag);
    if (editingImage?.id) {
      // For an existing entry, re-open the dialog with the fresh entry
      // from the reloaded catalog (so the follower count is current).
      if (result.freshImage) {
        setEditing({ image: result.freshImage });
      } else {
        // Entry was deleted by another tab.
        throw new Error(`The entry "${image.name}" was removed in the meantime.`);
      }
    }
    // For a new image (no ID), leave the dialog state alone — the user
    // can retry with the updated list visible.
    const err = new Error(conflictMessage);
    err.status = 412;
    throw err;
  }

  async function setDefault(imageId) {
    const previous = images.find((image) => image.isDefault);
    const target = images.find((image) => image.id === imageId);
    const previousAgents = previous && previous.id !== imageId ? pinnedAgentsWithToolboxImage(previous, currentInstances) : [];
    try {
      const next = setDefaultToolboxImageByID(images, imageId);
      if (next === null) {
        setError(conflictMessage);
        return;
      }
      await saveList(next, etag);
      if (previousAgents.length) setMoving({ agents: previousAgents, target: target.name, sourceReference: `${previous.repository}:${previous.tag}`, prompt: defaultImageChangePrompt(previousAgents.length) });
    } catch (err) {
      setError(conflictMessage);
    }
  }

  async function confirmDelete() {
    const imageId = deleting?.id;
    try {
      const next = deleteToolboxImageByID(images, imageId);
      if (next === null) {
        setError(conflictMessage);
        setDeleting(null);
        return;
      }
      await saveList(next, etag);
      setDeleting(null);
    } catch (err) {
      setError(conflictMessage);
      setDeleting(null);
    }
  }

  const missingGroups = missingToolboxImages(images, currentInstances);

  return <div>
    <p className="mb-3 text-xs leading-relaxed text-muted-foreground">Named agent-tools images, selectable on the New Instance dialog's Capabilities step (Toolbox → Configure).</p>
    {error && <p role="alert" className="mb-3 text-sm text-destructive">{error}</p>}
    {loading ? <p className="py-4 text-sm text-muted-foreground">Loading…</p> : <Card className="overflow-hidden">
      <Table className="table-fixed">
        <colgroup><col className="w-[13%]"/><col className="w-[33%]"/><col className="w-[18%]"/><col className="w-[13%]"/><col className="w-[9%]"/><col className="w-[6%]"/><col className="w-[8%]"/></colgroup>
        <Thead><Tr><Th>Name</Th><Th>Image</Th><Th>Description</Th><Th>Tools</Th><Th>Used by</Th><Th>Default</Th><Th /></Tr></Thead>
        <Tbody>
          {images.length === 0 && missingGroups.length === 0 && <Tr><Td colSpan={7} className="text-muted-foreground">No agent tools images configured yet.</Td></Tr>}
          {images.map((image) => {
            const reference = `${image.repository}:${image.tag}`;
            const tools = image.tools || [];
            return <Tr key={image.id || image.name}>
              <Td className="align-top"><span className="flex min-w-0 items-center gap-1.5"><span className="truncate" title={image.name}>{image.name}</span>{image.pullCredential && <KeyRound aria-label="Pull credential configured" className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}</span></Td>
              <Td className="align-top"><span className="flex min-w-0 font-mono text-xs" title={reference}><span className="truncate">{image.repository}</span><span className="shrink-0">:{image.tag}</span></span></Td>
              <Td className="align-top"><span className="block truncate text-sm" title={image.description || ""}>{image.description || "—"}</span></Td>
              <Td className="align-top"><span className="block truncate text-sm" title={tools.join(", ")}>{tools.length ? tools.slice(0, 3).join(", ") + (tools.length > 3 ? ` +${tools.length - 3}` : "") : "—"}</span></Td>
              <Td className="align-top text-center">{countAgentsWithToolboxImage(image, currentInstances) === 0 ? "—" : <Button variant="link" className="h-auto p-0" onClick={() => setMoving({ agents: agentsWithToolboxImage(image, currentInstances), sourceReference: reference })}>{agentCountLabel(countAgentsWithToolboxImage(image, currentInstances))}</Button>}</Td>
              <Td className="align-top text-center"><input type="radio" name="default-harness-tool-image" checked={!!image.isDefault} onChange={() => setDefault(image.id)} title="Use as the default agent tools image" /></Td>
              <Td className="align-top text-right whitespace-nowrap">
                <Button variant="ghost" size="icon" onClick={() => setEditing({ image })} title={`Edit ${image.name}`}><Pencil className="h-3.5 w-3.5" /></Button>
                <Button variant="ghost" size="icon" onClick={() => setDeleting({ id: image.id, image })} disabled={followersOfToolboxImage(image, currentInstances).length > 0} title={followersOfToolboxImage(image, currentInstances).length > 0 ? `Can't delete: ${agentCountLabel(followersOfToolboxImage(image, currentInstances).length)} ${followersOfToolboxImage(image, currentInstances).length === 1 ? "follows" : "follow"} this image` : `Delete ${image.name}`}><Trash2 className="h-3.5 w-3.5" /></Button>
              </Td>
            </Tr>;
          })}
          {missingGroups.map((group) => <Tr key={`missing-${group.reference}`}>
            <Td>—</Td>
            <Td className="font-mono text-xs">{group.reference}</Td>
            <Td>Not in catalog</Td>
            <Td>—</Td>
            <Td className="text-center"><Button variant="link" className="h-auto p-0" onClick={() => setMoving({ agents: group.agents, sourceReference: group.reference })}>{agentCountLabel(group.agents.length)}</Button></Td>
            <Td>—</Td>
            <Td>—</Td>
          </Tr>)}
        </Tbody>
      </Table>
      <div className="border-t border-border bg-muted/40 p-3"><Button variant="secondary" onClick={() => setEditing({ image: null })}><Plus className="h-4 w-4" /> Add image</Button></div>
    </Card>}
    {editing && <ImageDialog image={editing.image} followerCount={editing.image ? followersOfToolboxImage(editing.image, currentInstances).length : 0} onClose={() => setEditing(null)} onSave={saveImage} onNavigate={onNavigate} />}
    {moving && <MoveToolboxImageDialog agents={moving.agents} images={images} initialTarget={moving.target} sourceReference={moving.sourceReference} prompt={moving.prompt} onClose={() => setMoving(null)} onMoved={() => {
      api.listInstances().then(setCurrentInstances).catch(() => {});
    }} />}
    <ConfirmDialog open={deleting !== null} onOpenChange={(open) => !open && setDeleting(null)} title="Delete toolbox image" description="New agents will use the remaining default image. Agents must stop following this image before it can be deleted." confirmLabel="Delete image" onConfirm={confirmDelete} />
  </div>;
}
