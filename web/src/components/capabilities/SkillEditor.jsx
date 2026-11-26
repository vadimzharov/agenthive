import React, { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { Field } from "../ui/label";
import { Input, Textarea } from "../ui/input";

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

  useEffect(() => {
    if (!capability?.skill) return;
    api.getCapability(capability.id).then((detail) => {
      const parsed = parseSkill(detail.skill?.content || "");
      setName(parsed.name);
      setDescription(parsed.description);
      setBody(parsed.body);
    }).catch(() => {}).finally(() => setLoading(false));
  }, [capability]);

  async function handleSave() {
    setError("");
    setSaving(true);
    setSaved(false);
    try {
      const content = buildSkillContent({ name: name.trim(), description: description.trim(), body });
      if (capability.tier === "core") {
        const payload = {};
        payload[capability.skill.name] = content;
        await api.setHarnessSkills(payload);
      } else {
        // Extension: GET definition, set spec.skill.content, PUT back
        const def = await api.getCapabilityDefinition(capability.id);
        const newSpec = { ...def.spec, skill: { ...def.spec?.skill, content } };
        await api.putCapabilityDefinition(capability.id, { spec: newSpec });
      }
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
    </Card>
  );
}
