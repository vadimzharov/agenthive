import React, { useEffect, useMemo, useState } from "react";
import { Plus, Trash2, Pencil } from "lucide-react";
import { Card } from "./ui/card";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { PageHeader } from "./ui/PageHeader";
import { Input, Textarea } from "./ui/input";
import { Field } from "./ui/label";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { cn } from "../lib/utils";
import { api } from "../lib/api";
import { PullCredentialSelect } from "./PullCredentialSelect";
import { DOCS } from "../lib/docsLinks";
import { CatalogList, capabilityIdsOf } from "./capabilities/CatalogList";
import { CapabilityDetail } from "./capabilities/CapabilityDetail";
import { CoreOverview } from "./capabilities/CoreOverview";
import { FleetSettings } from "./capabilities/FleetSettings";
import { SkillEditor } from "./capabilities/SkillEditor";
import { DefinitionTab } from "./capabilities/DefinitionTab";
import { ToolboxImagesTable } from "./capabilities/ToolboxImagesTable";
import { AgentDefinitionsSection } from "./AgentDefinitionsSection";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";
import { helperFleetSettings } from "../lib/helper/harnessSettings.js";

const MAX_HEX_LABEL_LEN = 6;

const TABS = [
  { id: "agents", label: "Agents" },
  { id: "catalog", label: "Capabilities" },
  { id: "toolbox", label: "Toolbox" },
  { id: "skills", label: "Skills" },
];

export function HarnessPage({ instances = [], onNavigate, onCreateHelper }) {
  const [tab, setTab] = useState("catalog");
  const [detailId, setDetailId] = useState(null);
  const [detailTab, setDetailTab] = useState("overview");
  const [capabilityDetail, setCapabilityDetail] = useState(null);
  const [helperFleetSettings, setHelperFleetSettings] = useState("");
  const [detailLoading, setDetailLoading] = useState(false);
  // Full definition of the open extension ({spec, builtIn, status}); drives
  // the banners. definitionRevision remounts the Definition tab after a reset.
  const [definition, setDefinition] = useState(null);
  const [definitionRevision, setDefinitionRevision] = useState(0);
  const [agentDefinitionsDirty, setAgentDefinitionsDirty] = useState(false);

  const harnessOutdatedCount = useMemo(() => instances.filter((inst) => {
    if (!inst.updateAvailable || !inst.updateAvailable.reasons) return false;
    return inst.updateAvailable.reasons.some((r) => ["runtime image", "browser resources", "routing", "built-in skills"].includes(r.toLowerCase()));
  }).length, [instances]);

  const agentCount = useMemo(() => {
    if (!detailId) return 0;
    return instances.filter((inst) => capabilityIdsOf(inst).includes(detailId)).length;
  }, [instances, detailId]);

  useEffect(() => {
    if (!detailId) { setCapabilityDetail(null); setDefinition(null); setHelperFleetSettings(""); return; }
    setDetailLoading(true);
    setDefinition(null);
    setHelperFleetSettings("");
    api.getCapability(detailId).then((detail) => {
      setCapabilityDetail(detail);
      if (detail.tier === "extension") reloadDefinition(detailId);
    }).catch(() => setCapabilityDetail(null)).finally(() => setDetailLoading(false));
    api.getCapabilityFleetSettings(detailId).then(({ schema = [], values = {} }) => {
      setHelperFleetSettings(helperFleetSettings(schema, values));
    }).catch(() => setHelperFleetSettings(""));
  }, [detailId]);

  // After a definition save or reset, the header (name, summary, facts)
  // comes from the capability detail, so reload it too.
  function reloadDetail() {
    api.getCapability(detailId).then(setCapabilityDetail).catch(() => {});
  }

  function reloadDefinition(id = detailId) {
    api.getCapabilityDefinition(id).then(setDefinition).catch(() => setDefinition(null));
  }

  // Thrown errors reach ConfirmDialog, which shows them inline.
  async function handleReset() {
    setDefinition(await api.resetCapabilityDefinition(detailId));
    setDefinitionRevision((r) => r + 1);
    reloadDetail();
  }

  function handleCatalogSelect(id) { setDetailId(id); setDetailTab("overview"); }
  function handleCatalogBack() { setDetailId(null); setDetailTab("overview"); }

  return (
    <div>
      <PageHeader title="Harness" subtitle={<>
        Every image AgentHive deploys alongside the agent itself, fleet-wide capability settings, and the skills that teach the agent to use them.{" "}
        <a href={DOCS.harnessPage} target="_blank" rel="noopener" className="text-accent hover:underline text-xs">Learn more</a>
        {harnessOutdatedCount > 0 && <span className="block text-xs text-amber-300 mt-1">{harnessOutdatedCount} agent{harnessOutdatedCount !== 1 ? "s use" : " uses"} older settings — <a href="#agents" className="underline hover:text-amber-200">update on Agents page</a></span>}
      </>} actions={<AskHelperControl isAdmin onCreateHelper={onCreateHelper} placeID={detailId ? "harness/capability" : "harness/list"} conversationKey="harness" values={detailId ? {
        name: capabilityDetail?.name || detailId,
        origin: capabilityDetail?.source || (capabilityDetail?.tier === "core" ? "built-in" : "custom"),
        tab: detailTab,
        status: capabilityDetail?.definitionStatus?.message || capabilityDetail?.unavailableReason || "",
        agentCount,
        settings: helperFleetSettings,
      } : { tab }} />} />

      <div className="flex gap-6 border-b border-border mb-6">
        {TABS.map((t) => (
          <button
            key={t.id}
            type="button"
            onClick={() => { if (tab === "agents" && agentDefinitionsDirty && !window.confirm("Discard your unsaved agent definition changes?")) return; setTab(t.id); if (t.id !== "catalog") setDetailId(null); }}
            className={cn(
              "pb-2.5 text-sm transition-colors border-b-2 -mb-px",
              tab === t.id
                ? "border-accent text-foreground font-semibold"
                : "border-transparent text-muted-foreground font-medium hover:text-foreground"
            )}
          >
            {t.label}
          </button>
        ))}
      </div>

      {tab === "catalog" && (
        detailId ? (
          <CapabilityDetail capability={capabilityDetail} instances={instances} onBack={handleCatalogBack} activeTab={detailTab} onTabChange={setDetailTab} definition={definition} onReset={handleReset}>
            {detailTab === "overview" && <CoreOverview capability={capabilityDetail} instances={instances} agentCount={agentCount} />}
            {detailTab === "fleet-settings" && <FleetSettings id={detailId} instances={instances} onNavigate={onNavigate} />}
            {detailTab === "definition" && capabilityDetail?.tier === "extension" && <DefinitionTab key={definitionRevision} id={detailId} onDefinitionChange={setDefinition} onSaved={reloadDetail} />}
            {detailTab === "skill" && <SkillEditor capability={capabilityDetail} onSaved={capabilityDetail?.tier === "extension" ? () => reloadDefinition() : undefined} />}
            {detailTab === "agents" && <AgentsTab id={detailId} instances={instances} />}
          </CapabilityDetail>
        ) : <CatalogList instances={instances} onSelect={handleCatalogSelect} isAdmin />
      )}
      {tab === "agents" && <AgentDefinitionsSection instances={instances} onDirtyChange={setAgentDefinitionsDirty} onNavigate={onNavigate} />}
      {tab === "toolbox" && (
        <>
          <ToolboxImagesTable instances={instances} onNavigate={onNavigate} />
          <HarnessRuntimeImageSection onNavigate={onNavigate} />
        </>
      )}
      {tab === "skills" && <CustomSkillsSection />}
    </div>
  );
}

function AgentsTab({ id, instances = [] }) {
  const agentIds = useMemo(() => instances.filter((inst) => capabilityIdsOf(inst).includes(id)).map((inst) => inst.spec.id), [instances, id]);
  return (
    <div className="space-y-2">
      <p className="text-sm text-muted-foreground">{agentIds.length} agent{agentIds.length !== 1 ? "s" : ""} {agentIds.length === 1 ? "uses" : "use"} this capability.</p>
      {agentIds.length === 0 && <p className="rounded-md border border-border p-4 text-sm text-muted-foreground">No agents currently have this capability enabled.</p>}
      <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
        {instances.filter((inst) => capabilityIdsOf(inst).includes(id)).map((inst) => (
          <Card key={inst.spec.id} className="p-3">
            <p className="text-sm font-medium">{inst.spec.name}</p>
            <p className="text-xs text-muted-foreground">{inst.phase}</p>
          </Card>
        ))}
      </div>
    </div>
  );
}

// The agent-runtime image (issue #102) -- one fleet-wide value, not a
// catalog: mounted into every agent pod, toolbox or not, as the only
// source of what boots the pod, serves its terminal and runs the agent
// CLI. The toolbox catalog above only adds tools on top of it. Also holds the toolbox's own Hive map hex
// label, the same per-capability HarnessCapabilityLabels field every
// Capabilities card carries. Labels are read fresh and written back whole
// so this card never clobbers a label edited elsewhere.
function HarnessRuntimeImageSection({ onNavigate }) {
  const [img, setImg] = useState(null);
  const [toolboxLabel, setToolboxLabel] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    Promise.all([api.getHarnessRuntimeImage(), api.getHarnessCapabilityLabels()])
      .then(([loadedImg, labels]) => {
        setImg(loadedImg);
        setToolboxLabel(labels.toolboxLabel || "");
      })
      .catch((err) => setError(`Failed to load: ${err.message}`));
  }, []);

  async function handleSave() {
    setError("");
    setJustSaved(false);
    setSaving(true);
    try {
      setImg(await api.setHarnessRuntimeImage({ repository: img.repository.trim(), tag: img.tag.trim(), pullCredential: img.pullCredential || "" }));
      const labels = await api.getHarnessCapabilityLabels();
      const saved = await api.setHarnessCapabilityLabels({ ...labels, toolboxLabel: toolboxLabel.trim() });
      setToolboxLabel(saved.toolboxLabel || "");
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="mt-8">
      <p className="text-sm font-semibold">Agent runtime</p>
      <p className="text-xs text-muted-foreground mt-0.5 mb-3 leading-relaxed">
        Mounted into every agent pod, with or without a toolbox: tini, tmux, ttyd and the Claude/Codex CLIs --
        everything the agent and its terminal need to run, nothing else. A toolbox (above) only adds tools on top,
        so a custom toolbox doesn't need any of these. Applies to an instance when it's next created or edited. Leave
        a field empty to use the agenthive chart's <code>instanceDefaults.runtimeImage</code>.
      </p>
      {!img ? (
        <p className="text-sm text-muted-foreground py-4">{error || "Loading…"}</p>
      ) : (
        <Card className="p-4 space-y-3">
          <div className="grid gap-3 sm:grid-cols-[2fr_1fr]">
            <Field label="Repository">
              <Input
                value={img.repository}
                onChange={(e) => {
                  setJustSaved(false);
                  setImg((s) => ({ ...s, repository: e.target.value }));
                }}
                placeholder="ghcr.io/vadimzharov/agenthive-agent-runtime"
              />
            </Field>
            <Field label="Tag">
              <Input
                value={img.tag}
                onChange={(e) => {
                  setJustSaved(false);
                  setImg((s) => ({ ...s, tag: e.target.value }));
                }}
                placeholder="v0.1.0"
              />
            </Field>
          </div>
          <PullCredentialSelect value={img.pullCredential || ""} onChange={(pullCredential) => { setJustSaved(false); setImg((current) => ({ ...current, pullCredential })); }} onCreateClick={onNavigate} />
          <Field label="Toolbox hex label" hint="(shown on the Hive map for instances that have the toolbox on)">
            <Input
              className="max-w-[140px]"
              value={toolboxLabel}
              maxLength={MAX_HEX_LABEL_LEN}
              onChange={(e) => {
                setJustSaved(false);
                setToolboxLabel(e.target.value.slice(0, MAX_HEX_LABEL_LEN));
              }}
              placeholder="TOOLS"
            />
          </Field>
          <div className="flex items-center gap-2">
            <Button onClick={handleSave} disabled={saving}>
              {saving ? "Saving…" : "Save"}
            </Button>
            {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
            {error && <span className="text-sm text-destructive">{error}</span>}
          </div>
        </Card>
      )}
    </div>
  );
}

// Settings for each optional capability an instance can individually
// enable -- shown as a list of cards, one per capability, matching
// internal/instances/capabilities.go's capabilityRegistry (buildkit,
// registry, codeServer, k8sSandbox, k8sAwareness, opencodeTerminal) --
// the last one shown as the generic "Terminal" card, since its hex label
// covers every agent type's terminal, not just opencode's.
// Every card also carries that capability's own Hive map hex label field
// (HarnessCapabilityLabels) -- it lives inside the capability's own
// settings, not a separate tile, since it's just another fleet-wide
// setting of that capability, saved by that card's own Save button.
// The terminal otherwise has no fleet-wide settings of its own, so
// its card exists purely to hold that one field. Each card has a
// Settings/Skill toggle for the capabilities that have a skill
// (buildkitd, registry, k8s-sandbox, k8s-awareness) -- code-server and
// the terminal don't, neither is a SkillProvider. All backend
// resources involved (the shared HarnessCapabilityImages struct behind
// buildkitd/registry/code-server's image fields, HarnessCapabilityLabels
// behind every card's hex label field, the HarnessSkill map behind every
// skill editor, and k8s-sandbox's own independent quota settings) are
// fetched and saved here at the section level, not per card -- so
// toggling a card's view or saving from one card never silently drops an
// edit sitting in another.

const EMPTY_SKILL_FORM = { name: "", description: "", body: "", showOnHive: false, hiveLabel: "" };

// Custom skills library (issue #27) — user-defined SKILL.md files,
// attachable per instance. CRUD via /api/custom-skills, stored as
// individual ConfigMaps (agenthive-skill-<name>). showOnHive/hiveLabel
// (issue #121) are display-only: they draw an extra hex on the Hive view
// for every agent the skill is attached to.
function CustomSkillsSection() {
  const [skills, setSkills] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState(null); // skill being edited/created
  const [editForm, setEditForm] = useState(EMPTY_SKILL_FORM);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);
  const [deleting, setDeleting] = useState(null);
  const [confirmDelete, setConfirmDelete] = useState(null);

  useEffect(() => {
    api.listCustomSkills()
      .then(setSkills)
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  function reload() {
    setLoading(true);
    setError("");
    api.listCustomSkills()
      .then(setSkills)
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }

  function openCreate() {
    setEditing(null);
    setEditForm(EMPTY_SKILL_FORM);
    setError("");
    setDialogOpen(true);
  }

  function openEdit(skill) {
    setEditing(skill);
    setEditForm({
      name: skill.name,
      description: skill.description,
      body: skill.body,
      showOnHive: !!skill.showOnHive,
      hiveLabel: skill.hiveLabel || "",
    });
    setError("");
    setDialogOpen(true);
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const payload = {
        name: editForm.name.trim(),
        description: editForm.description.trim(),
        body: editForm.body,
        showOnHive: editForm.showOnHive,
        hiveLabel: editForm.hiveLabel.trim(),
      };
      let result;
      if (editing) {
        const { name: _name, ...update } = payload;
        result = await api.updateCustomSkill(editing.name, update);
      } else {
        result = await api.createCustomSkill(payload);
      }
      setJustSaved(true);
      setDialogOpen(false);
      setEditing(null);
      setEditForm(EMPTY_SKILL_FORM);
      // Update or add in list
      setSkills((prev) => {
        const idx = prev.findIndex((s) => s.name === result.name);
        if (idx >= 0) {
          const next = [...prev];
          next[idx] = result;
          return next;
        }
        return [...prev, result];
      });
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  async function handleDelete(skill) {
    setConfirmDelete(skill);
  }

  async function confirmDeleteSkill() {
    const skill = confirmDelete;
    setDeleting(skill.name);
    setError("");
    try {
      await api.deleteCustomSkill(skill.name);
      setSkills((prev) => prev.filter((s) => s.name !== skill.name));
      setDeleting(null);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
      setDeleting(null);
    } finally {
      setConfirmDelete(null);
    }
  }

  if (loading) {
    return <p className="text-sm text-muted-foreground py-4">Loading…</p>;
  }

  return (
    <div>
      <p className="text-xs text-muted-foreground mb-3 leading-relaxed">
        User-defined skills, attachable to individual instances. Each skill is a single SKILL.md file that gets
        mounted into the agent's discovery directory.
      </p>
      {error && <p className="text-sm text-destructive mb-3">{error}</p>}
      <Card className="overflow-hidden">
        <Table>
          <Thead>
            <Tr>
              <Th>Name</Th>
              <Th>Description</Th>
              <Th>Body (preview)</Th>
              <Th>Used by</Th>
              <Th></Th>
            </Tr>
          </Thead>
          <Tbody>
            {skills.length === 0 ? (
              <Tr>
                <Td colSpan={5} className="text-muted-foreground">
                  No custom skills yet. Click "Add skill" to create one.
                </Td>
              </Tr>
            ) : (
              skills.map((skill) => (
                <Tr key={skill.name}>
                  <Td className="font-medium">
                    {skill.name}
                    {skill.showOnHive && (
                      <span
                        className="ml-2 rounded border border-accent px-1.5 py-0.5 text-[10px] font-bold text-accent"
                        title="Shown on the Hive view with this label"
                      >
                        {skill.hiveLabel}
                      </span>
                    )}
                  </Td>
                  <Td className="text-muted-foreground" style={{ maxWidth: 280 }}>{skill.description}</Td>
                  <Td className="font-mono text-xs text-muted-foreground" style={{ maxWidth: 220, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                    {skill.body.split("\n")[0]}
                  </Td>
                  <Td>
                    <span className="text-xs text-muted-foreground">
                      {skill.usedBy?.length ? skill.usedBy.join(", ") : "—"}
                    </span>
                    {skill.outdatedIn && skill.outdatedIn.length > 0 && (
                      <span className="ml-1 text-xs" style={{ color: "#c084fc" }}>{skill.outdatedIn.length} need update</span>
                    )}
                  </Td>
                  <Td className="text-right whitespace-nowrap">
                    <Button variant="secondary" size="sm" onClick={() => openEdit(skill)}>
                      <Pencil className="h-3 w-3" /> Edit
                    </Button>
                    {/* In use: the API refuses the delete (409), so say why up front. */}
                    <span title={skill.usedBy?.length ? `Attached to ${skill.usedBy.join(", ")} -- detach it from each agent first` : "Delete skill"}>
                      <Button
                        variant="ghost"
                        size="icon"
                        onClick={() => handleDelete(skill)}
                        disabled={deleting === skill.name || skill.usedBy?.length > 0}
                        aria-label="Delete skill"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </span>
                  </Td>
                </Tr>
              ))
            )}
          </Tbody>
        </Table>
        <div className="flex items-center justify-between gap-3 border-t border-border bg-muted/40 p-4">
          <Button variant="secondary" onClick={openCreate}>
            <Plus className="h-4 w-4" /> Add skill
          </Button>
          <div className="flex items-center gap-2">
            {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
            {error && <span className="text-sm text-destructive">{error}</span>}
          </div>
        </div>
      </Card>

      {/* Create/Edit dialog */}
      <Dialog
        open={dialogOpen}
        onOpenChange={(open) => {
          if (!open) {
            setDialogOpen(false);
            setEditing(null);
            setEditForm(EMPTY_SKILL_FORM);
            setError("");
          }
        }}
      >
        <DialogContent>
          <DialogHeader title={editing ? `Edit "${editing.name}"` : "Create custom skill"} />
          <DialogBody>
            <Field label="Name" hint="DNS label — used in ConfigMap and mount paths. Cannot match a built-in skill name.">
              <Input
                required
                disabled={!!editing}
                pattern="[a-z0-9]+(-[a-z0-9]+)*"
                maxLength={57}
                placeholder="my-skill-name"
                value={editForm.name}
                onChange={(e) => setEditForm((f) => ({ ...f, name: e.target.value }))}
              />
            </Field>
            <Field label="Description" hint="Required — determines when the agent uses this skill. Rendered into SKILL.md frontmatter.">
              <Input
                required
                maxLength={1024}
                placeholder="Review Kubernetes manifests before deploying"
                value={editForm.description}
                onChange={(e) => setEditForm((f) => ({ ...f, description: e.target.value }))}
              />
            </Field>
            <Field label="Body (Markdown)" hint="The skill instructions the agent reads.">
              <Textarea
                className="w-full min-h-[160px] resize-y font-mono text-xs"
                placeholder="## My Skill&#10;&#10;Instructions for the agent..."
                value={editForm.body}
                onChange={(e) => setEditForm((f) => ({ ...f, body: e.target.value }))}
              />
            </Field>
            <label className="flex items-center gap-2 text-sm mt-1">
              <Checkbox
                checked={editForm.showOnHive}
                onCheckedChange={(v) => setEditForm((f) => ({ ...f, showOnHive: v === true }))}
              />
              Show on the Hive view
            </label>
            {editForm.showOnHive && (
              <Field
                label="Hive label"
                hint={`Drawn on the skill's hex next to every agent it's attached to. Up to ${MAX_HEX_LABEL_LEN} characters.`}
              >
                <Input
                  required
                  maxLength={MAX_HEX_LABEL_LEN}
                  placeholder="LINT"
                  value={editForm.hiveLabel}
                  onChange={(e) => setEditForm((f) => ({ ...f, hiveLabel: e.target.value }))}
                />
              </Field>
            )}
            {error && <p className="text-sm text-destructive mt-2">{error}</p>}
          </DialogBody>
          <DialogFooter>
            <Button variant="secondary" onClick={() => { setDialogOpen(false); setEditing(null); setEditForm(EMPTY_SKILL_FORM); setError(""); }}>
              Cancel
            </Button>
            <Button onClick={handleSave} disabled={saving || !editForm.name || !editForm.description || (editForm.showOnHive && !editForm.hiveLabel.trim())}>
              {saving ? "Saving…" : editing ? "Save changes" : "Create skill"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!confirmDelete}
        onOpenChange={(open) => !open && setConfirmDelete(null)}
        title="Delete skill"
        description={`Are you sure you want to delete "${confirmDelete?.name}"? This cannot be undone.`}
        onConfirm={confirmDeleteSkill}
      />
    </div>
  );
}
