import React, { useEffect, useState } from "react";
import { AlertTriangle, Eye, RotateCcw } from "lucide-react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { Field } from "../ui/label";
import { Input, Textarea } from "../ui/input";
import { ConfirmDialog } from "../ui/confirm-dialog";

const FRONTMATTER_RE = /^---\n([\s\S]*?)\n---\n?([\s\S]*)$/;

function parseSkill(content) {
  const m = (content || "").match(FRONTMATTER_RE);
  if (!m) return { name: "", description: "", body: content || "" };
  const nameMatch = m[1].match(/^name:\s*(.*)$/m);
  const descMatch = m[1].match(/^description:\s*(.*)$/m);
  return { name: nameMatch ? nameMatch[1] : "", description: descMatch ? descMatch[1] : "", body: m[2].replace(/^\n+/, "") };
}

function buildSkillContent({ name, description, body }) {
  return `---\nname: ${name}\ndescription: ${description}\n---\n\n${body}`;
}

export function SkillEditor({ capability, onSaved }) {
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [body, setBody] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");
  const [detail, setDetail] = useState(null);
  const [revertOpen, setRevertOpen] = useState(false);
  const [showDiff, setShowDiff] = useState(false);

  useEffect(() => {
    if (!capability?.skill) return;
    api.getCapability(capability.id).then((result) => {
      setDetail(result);
      const parsed = parseSkill(result.skill?.content || "");
      setName(parsed.name);
      setDescription(parsed.description);
      setBody(parsed.body);
    }).catch(() => {}).finally(() => setLoading(false));
  }, [capability]);

  async function handleRevert() {
    setError("");
    try {
      await api.revertCapabilitySkill(capability.id);
      const result = await api.getCapability(capability.id);
      setDetail(result);
      const parsed = parseSkill(result.skill?.content || "");
      setName(parsed.name); setDescription(parsed.description); setBody(parsed.body);
      setRevertOpen(false);
      onSaved?.();
    } catch (err) {
      setError(err.message);
    }
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    setSaved(false);
    try {
      const content = buildSkillContent({ name: name.trim(), description: description.trim(), body });
      if (capability.tier === "core") {
        await api.setCapabilitySkill(capability.id, content);
      } else {
        // Extension: GET definition, set spec.skill.content, PUT back
        const def = await api.getCapabilityDefinition(capability.id);
        const newSpec = { ...def.spec, skill: { ...def.spec?.skill, content } };
        await api.putCapabilityDefinition(capability.id, { spec: newSpec });
      }
      const result = await api.getCapability(capability.id);
      setDetail(result);
      setSaved(true);
      onSaved?.();
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  if (!capability?.skill) return <p className="py-5 text-sm text-muted-foreground">This capability has no skill.</p>;

  return (
    <Card className="p-5">
      <h4 className="mb-1 text-sm font-semibold">Skill: {capability.skill.name}</h4>
      {detail?.skill?.edited && <div className="my-3 flex items-center gap-2"><span className="rounded-full border border-sky-500/40 px-2 py-0.5 text-[10px] text-sky-400">Edited</span><Button type="button" variant="secondary" size="sm" onClick={() => setRevertOpen(true)}><RotateCcw className="mr-1 h-3 w-3"/>Revert to built-in</Button></div>}
      {detail?.skill?.newerBuiltInAvailable && <div role="status" className="my-3 rounded-md border border-amber-500/40 bg-amber-500/10 p-3 text-sm"><p className="font-semibold"><AlertTriangle className="mr-1 inline h-4 w-4"/>Newer built-in available</p><p className="mt-1 text-xs">Review the bundled version and re-edit your skill or revert to it.</p><Button type="button" variant="ghost" size="sm" onClick={() => setShowDiff((v) => !v)}><Eye className="mr-1 h-3 w-3"/>{showDiff ? "Hide differences" : "Show differences"}</Button>{showDiff && <div className="mt-3"><div className="grid gap-3 md:grid-cols-2">
          <section><h5 className="mb-1 text-xs font-semibold">Your edit</h5><pre className="max-h-80 overflow-auto whitespace-pre-wrap rounded-md border border-border p-3 font-mono text-xs">{detail.skill.content || ""}</pre></section>
          <section><h5 className="mb-1 text-xs font-semibold">Built-in</h5><pre className="max-h-80 overflow-auto whitespace-pre-wrap rounded-md border border-border p-3 font-mono text-xs">{detail.skill.default || ""}</pre></section>
        </div></div>}</div>}
      <p className="mb-4 text-xs text-muted-foreground">
        The SKILL.md file this capability teaches the agent. Changes apply to new agents; existing agents pick it up on update.
      </p>
      <Field label="Name"><Input value={name} onChange={(event) => setName(event.target.value)} /></Field>
      <Field label="Description"><Input value={description} onChange={(event) => setDescription(event.target.value)} /></Field>
      <Field label="Body (Markdown)"><Textarea className="min-h-[240px] resize-y font-mono text-xs" value={body} onChange={(event) => setBody(event.target.value)} /></Field>
      <div className="mt-4 flex items-center gap-2">
        <Button onClick={handleSave} disabled={saving}>{saving ? "Saving…" : "Save"}</Button>
        {saved && <span className="text-sm text-muted-foreground">Saved.</span>}
        {error && <span className="text-sm text-destructive">{error}</span>}
      </div>
      <ConfirmDialog open={revertOpen} onOpenChange={setRevertOpen} title="Revert to built-in" description="Your edited skill will be replaced with the bundled version." confirmLabel="Revert to built-in" destructive onConfirm={handleRevert}/>
    </Card>
  );
}
