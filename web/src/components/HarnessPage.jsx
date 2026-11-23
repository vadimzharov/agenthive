import React, { useEffect, useState } from "react";
import { Plus, Trash2, Pencil } from "lucide-react";
import { Card } from "./ui/card";
import { SettingsTile } from "./ui/settings-tile";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Input, Textarea } from "./ui/input";
import { Field, Hint } from "./ui/label";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { cn } from "../lib/utils";
import { api } from "../lib/api";

const TABS = [
  { id: "tools", label: "Toolbox" },
  { id: "capabilities", label: "Capabilities" },
  { id: "skills", label: "Skills" },
];

// Longest a hex label can be -- mirrors the Go backend's maxHexLabelLen
// (internal/instances/agent_settings.go) so the input can't even accept
// more than the server would reject.
const MAX_HEX_LABEL_LEN = 6;

// "Harness" -- everything AgentHive deploys around the agent itself: the
// toolbox image catalog (optional per instance), the agent-runtime image
// every instance gets, and
// settings for each optional Capability an instance can individually
// enable (buildkitd, registry, code-server, the Kubernetes sandbox -- the
// same things internal/instances/capabilities.go's capabilityRegistry
// registers). Each capability's own SKILL.md (buildkitd/registry/
// k8s-sandbox -- not code-server, which isn't a SkillProvider) lives right
// inside that capability's own card on the Capabilities tab, not a
// separate tab -- a capability and the skill it teaches the agent are one
// thing from an admin's point of view, almost never edited independently
// of each other.
export function HarnessPage({ instances = [] }) {
  const [tab, setTab] = useState("tools");
  // Count agents whose updateAvailable.reasons include a Harness category (#240)
  const harnessOutdatedCount = instances.filter((inst) => {
    if (!inst.updateAvailable || !inst.updateAvailable.reasons) return false;
    return inst.updateAvailable.reasons.some((r) =>
      ["runtime image", "browser resources", "routing", "built-in skills"].includes(r.toLowerCase())
    );
  }).length;
  return (
    <div>
      <div className="mb-5">
        <h2 className="text-lg font-semibold">Harness</h2>
        <p className="text-sm text-muted-foreground mt-0.5">
          Every image AgentHive deploys alongside the agent itself, fleet-wide capability settings, and the skills
          that teach the agent to use them.
        </p>
        {harnessOutdatedCount > 0 && (
          <p className="text-xs text-amber-300 mt-1">
            {harnessOutdatedCount} agent{harnessOutdatedCount !== 1 ? "s use" : " uses"} older settings —{" "}
            <a href="#agents" className="underline hover:text-amber-200">update on Agents page</a>
          </p>
        )}
      </div>

      <div className="flex gap-6 border-b border-border mb-6">
        {TABS.map((t) => (
          <button
            key={t.id}
            type="button"
            onClick={() => setTab(t.id)}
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

      {tab === "tools" && (
        <>
          <HarnessToolImagesSection />
          <HarnessRuntimeImageSection />
        </>
      )}
      {tab === "capabilities" && <HarnessCapabilitiesSection />}
      {tab === "skills" && <CustomSkillsSection />}
    </div>
  );
}

// Named agent-tools images (the optional toolbox -- kubectl, helm, git,
// ... -- copied or mounted into agent pods that have it on) available to
// pick from in the New Instance dialog. Exactly one is the default used
// when an instance doesn't pick a different one. Same bulk-replace-on-Save
// convention as SettingsPage's LLMEndpointsTile: edits happen to local
// state, one Save PUTs the whole list.
function HarnessToolImagesSection() {
  const [images, setImages] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getHarnessToolImages()
      .then(setImages)
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  function update(i, field, value) {
    setJustSaved(false);
    setImages((rows) => rows.map((r, idx) => (idx === i ? { ...r, [field]: value } : r)));
  }

  function addRow() {
    setJustSaved(false);
    setImages((rows) => [
      ...rows,
      { name: "", repository: "", tag: "", comment: "", isDefault: rows.length === 0 },
    ]);
  }

  function removeRow(i) {
    setJustSaved(false);
    setImages((rows) => {
      const removedWasDefault = rows[i].isDefault;
      const next = rows.filter((_, idx) => idx !== i);
      if (removedWasDefault && next.length > 0 && !next.some((r) => r.isDefault)) {
        next[0] = { ...next[0], isDefault: true };
      }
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
      const saved = await api.setHarnessToolImages(
        images.map((img) => ({
          name: img.name.trim(),
          repository: img.repository.trim(),
          tag: img.tag.trim(),
          comment: img.comment.trim(),
          isDefault: !!img.isDefault,
        }))
      );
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
        Named agent-tools images, selectable in the New Instance dialog's Image &amp; tools section.
      </p>
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <Card className="overflow-hidden">
          <Table>
            <Thead>
              <Tr>
                <Th>Name</Th>
                <Th>Repository</Th>
                <Th>Tag</Th>
                <Th>Comment</Th>
                <Th>Default</Th>
                <Th></Th>
              </Tr>
            </Thead>
            <Tbody>
              {images.length === 0 ? (
                <Tr>
                  <Td colSpan={6} className="text-muted-foreground">
                    No agent tools images configured yet.
                  </Td>
                </Tr>
              ) : (
                images.map((img, i) => (
                  <Tr key={i}>
                    <Td>
                      <Input value={img.name} onChange={(e) => update(i, "name", e.target.value)} placeholder="Default" />
                    </Td>
                    <Td>
                      <Input
                        value={img.repository}
                        onChange={(e) => update(i, "repository", e.target.value)}
                        placeholder="registry.example.com/agent-tools"
                      />
                    </Td>
                    <Td>
                      <Input value={img.tag} onChange={(e) => update(i, "tag", e.target.value)} placeholder="v0.1.2" />
                    </Td>
                    <Td>
                      <Textarea
                        rows={2}
                        className="min-w-[200px] resize-y"
                        value={img.comment}
                        onChange={(e) => update(i, "comment", e.target.value)}
                        placeholder="What's different about this one"
                      />
                    </Td>
                    <Td className="text-center">
                      <input
                        type="radio"
                        name="default-harness-tool-image"
                        checked={!!img.isDefault}
                        onChange={() => setDefault(i)}
                        title="Use as the default agent tools image"
                      />
                    </Td>
                    <Td className="text-right">
                      <Button variant="ghost" size="icon" onClick={() => removeRow(i)} title="Remove image">
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </Td>
                  </Tr>
                ))
              )}
            </Tbody>
          </Table>
          <div className="flex items-center justify-between gap-3 border-t border-border bg-muted/40 p-4">
            <Button variant="secondary" onClick={addRow}>
              <Plus className="h-4 w-4" /> Add image
            </Button>
            <div className="flex items-center gap-2">
              {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
              {error && <span className="text-sm text-destructive">{error}</span>}
              <Button onClick={handleSave} disabled={saving}>
                {saving ? "Saving…" : "Save"}
              </Button>
            </div>
          </div>
        </Card>
      )}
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
function HarnessRuntimeImageSection() {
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
      setImg(await api.setHarnessRuntimeImage({ repository: img.repository.trim(), tag: img.tag.trim() }));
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

// BuildkitIsolationTile: isolation mode, userNamespace, runtimeClassName
// for buildkitd — separate from the image/resource settings in the
// buildkitd card above. Edits GET/PUT /api/settings/buildkit.
function BuildkitIsolationTile() {
  const [isolation, setIsolation] = useState("rootless");
  const [userNamespace, setUserNamespace] = useState(true);
  const [runtimeClassName, setRuntimeClassName] = useState("");
  const [runtimeClasses, setRuntimeClasses] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    Promise.all([
      api.getBuildkitSettings().catch(() => ({ isolation: "rootless", userNamespace: true, runtimeClassName: "" })),
      api.listRuntimeClasses().catch(() => []),
    ]).then(([settings, rcs]) => {
      setIsolation(settings.isolation || "rootless");
      setUserNamespace(settings.userNamespace !== false);
      setRuntimeClassName(settings.runtimeClassName || "");
      setRuntimeClasses(rcs);
    })
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setBuildkitSettings({
        isolation,
        userNamespace,
        runtimeClassName: isolation === "kata" ? runtimeClassName : "",
      });
      setIsolation(saved.isolation || "rootless");
      setUserNamespace(saved.userNamespace !== false);
      setRuntimeClassName(saved.runtimeClassName || "");
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Docker build (buildkitd)"
      description="Isolation mode for buildkitd across all instances. Changing the mode marks buildkit-enabled agents as &quot;Update available&quot; — run Update (or Update all) to apply."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && (
            <span className="text-sm text-muted-foreground">Saved. Buildkit agents will show &quot;Update available&quot;.</span>
          )}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="space-y-4 max-w-lg">
          <Field label="Isolation mode">
            <select
              className="flex h-9 w-full rounded-md border border-input bg-background px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
              value={isolation}
              onChange={(e) => { setJustSaved(false); setIsolation(e.target.value); }}
            >
              <option value="rootless">rootless (recommended)</option>
              <option value="kata">kata</option>
              <option value="privileged">privileged</option>
            </select>
          </Field>
          {isolation === "rootless" && (
            <div className="space-y-2">
              <label className="flex items-center gap-2 text-sm">
                <Checkbox
                  checked={userNamespace}
                  onCheckedChange={(v) => { setJustSaved(false); setUserNamespace(v === true); }}
                />
                <span>Pod user namespace</span>
              </label>
              <p className="text-xs text-muted-foreground ml-6">
                Needs Kubernetes ≥ 1.33 and runtime support; turn off if buildkitd pods fail with a user-namespace error.
              </p>
            </div>
          )}
          {isolation === "kata" && (
            <Field label="RuntimeClass">
              <select
                className="flex h-9 w-full rounded-md border border-input bg-background px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                value={runtimeClassName}
                onChange={(e) => { setJustSaved(false); setRuntimeClassName(e.target.value); }}
              >
                <option value="">— select —</option>
                {runtimeClasses.map((rc) => (
                  <option key={rc.name} value={rc.name}>{rc.name} ({rc.handler})</option>
                ))}
              </select>
            </Field>
          )}
          {isolation === "privileged" && (
            <div className="rounded-md border border-red-500/30 bg-red-500/10 px-3 py-2 text-sm text-red-300">
              buildkitd runs privileged: anyone controlling this agent&apos;s builds can gain root on the node
            </div>
          )}
        </div>
      )}
    </SettingsTile>
  );
}

function HarnessCapabilitiesSection() {
  const [images, setImages] = useState(null);
  const [resources, setResources] = useState(null);
  const [labels, setLabels] = useState(null);
  const [skills, setSkills] = useState(null);
  const [sandbox, setSandbox] = useState(null);
  const [view, setView] = useState({
    buildkitd: "settings",
    registry: "settings",
    browser: "settings",
    "k8s-sandbox": "settings",
    "k8s-awareness": "settings",
  });
  const [loadError, setLoadError] = useState("");
  const [loading, setLoading] = useState(true);

  const [imagesSaving, setImagesSaving] = useState(false);
  const [imagesJustSaved, setImagesJustSaved] = useState(false);
  const [imagesError, setImagesError] = useState("");
  // Which capability card's Save button was actually clicked -- the save
  // itself always PUTs the whole images+resources blob (every capability
  // shares one ConfigMap-backed settings object, same as every other
  // flat Settings tile), but showing "Saved."/an error under every card
  // regardless of which one the admin clicked read as "all three just
  // got changed", not "the blob holding all three was re-saved,
  // unedited fields untouched". Gating the feedback by key keeps the
  // save itself whole while only the clicked card visibly confirms it.
  const [imagesFeedbackKey, setImagesFeedbackKey] = useState(null);

  // Labels have no save flow of their own -- each capability's hex label
  // field is saved by that card's own Save button, alongside whatever
  // else that card already saves (see handleSaveImages/handleSaveSandbox
  // below, and handleSaveLabelOnly for the two cards -- k8s-awareness,
  // terminal -- that have nothing else to save).
  const [labelsSaving, setLabelsSaving] = useState(false);
  const [labelsJustSaved, setLabelsJustSaved] = useState(false);
  const [labelsError, setLabelsError] = useState("");
  const [labelsFeedbackKey, setLabelsFeedbackKey] = useState(null);

  const [skillsSaving, setSkillsSaving] = useState(false);
  const [skillsJustSaved, setSkillsJustSaved] = useState(false);
  const [skillsError, setSkillsError] = useState("");

  const [sandboxSaving, setSandboxSaving] = useState(false);
  const [sandboxJustSaved, setSandboxJustSaved] = useState(false);
  const [sandboxError, setSandboxError] = useState("");

  useEffect(() => {
    Promise.all([
      api.getHarnessCapabilityImages(),
      api.getHarnessCapabilityResources(),
      api.getHarnessCapabilityLabels(),
      api.getHarnessSkills(),
      api.getK8sSandboxSettings(),
    ])
      .then(([loadedImages, loadedResources, loadedLabels, loadedSkills, loadedSandbox]) => {
        setImages(loadedImages);
        setResources(loadedResources);
        setLabels(loadedLabels);
        setSkills(loadedSkills);
        setSandbox(loadedSandbox);
      })
      .catch((err) => setLoadError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  function setCardView(key, next) {
    setView((v) => ({ ...v, [key]: next }));
  }

  function updateImage(field, value) {
    setImagesJustSaved(false);
    setImagesFeedbackKey(null);
    setImages((s) => ({ ...s, [field]: value }));
  }

  function updateResource(field, value) {
    setImagesJustSaved(false);
    setImagesFeedbackKey(null);
    setResources((s) => ({ ...s, [field]: value }));
  }

  function updateLabel(field, value) {
    setImagesJustSaved(false);
    setSandboxJustSaved(false);
    setLabelsJustSaved(false);
    setLabels((s) => ({ ...s, [field]: value.slice(0, MAX_HEX_LABEL_LEN) }));
  }

  function updateSkillField(key, field, value) {
    setSkillsJustSaved(false);
    setSkills((s) => {
      const next = { ...parseSkill(s[key].content), [field]: value };
      return { ...s, [key]: { ...s[key], content: buildSkillContent(next) } };
    });
  }

  function revertSkill(key) {
    setSkillsJustSaved(false);
    setSkills((s) => ({ ...s, [key]: { ...s[key], content: s[key].default } }));
  }

  function updateSandbox(field, value) {
    setSandboxJustSaved(false);
    setSandbox((s) => ({ ...s, [field]: value }));
  }

  // One combined save for both images and resources -- they're shown
  // together in each capability's card, so a single Save button covers
  // both rather than making the admin click two. Sequential, not
  // Promise.all: both PUTs read-modify-write the same agent-settings
  // ConfigMap, and firing them concurrently raced two independent
  // Update calls against the same resourceVersion -- confirmed live,
  // the second one failing with a 409 Conflict ("the object has been
  // modified; please apply your changes to the latest version").
  async function handleSaveImages(key) {
    setImagesError("");
    setImagesJustSaved(false);
    setImagesFeedbackKey(key);
    setImagesSaving(true);
    try {
      setImages(await api.setHarnessCapabilityImages(images));
      setResources(await api.setHarnessCapabilityResources(resources));
      setLabels(await api.setHarnessCapabilityLabels(labels));
      setImagesJustSaved(true);
    } catch (err) {
      setImagesError(err.message);
    } finally {
      setImagesSaving(false);
    }
  }

  // For the two cards (k8s-awareness, terminal) whose only
  // fleet-wide setting is their own hex label -- everything else here
  // saves labels as a side effect of saving what else is on that card
  // (see handleSaveImages/handleSaveSandbox).
  async function handleSaveLabelOnly(key) {
    setLabelsError("");
    setLabelsJustSaved(false);
    setLabelsFeedbackKey(key);
    setLabelsSaving(true);
    try {
      setLabels(await api.setHarnessCapabilityLabels(labels));
      setLabelsJustSaved(true);
    } catch (err) {
      setLabelsError(err.message);
    } finally {
      setLabelsSaving(false);
    }
  }

  async function handleSaveSkills() {
    setSkillsError("");
    setSkillsSaving(true);
    try {
      const payload = {};
      for (const { key } of SKILLS) payload[key] = skills[key].content;
      setSkills(await api.setHarnessSkills(payload));
      setSkillsJustSaved(true);
    } catch (err) {
      setSkillsError(err.message);
    } finally {
      setSkillsSaving(false);
    }
  }

  async function handleSaveSandbox() {
    setSandboxError("");
    setSandboxJustSaved(false);
    setSandboxSaving(true);
    try {
      setSandbox(await api.setK8sSandboxSettings(sandbox));
      setLabels(await api.setHarnessCapabilityLabels(labels));
      setSandboxJustSaved(true);
    } catch (err) {
      setSandboxError(err.message);
    } finally {
      setSandboxSaving(false);
    }
  }

  if (loading || !images || !resources || !labels || !skills || !sandbox) {
    return <p className="text-sm text-muted-foreground py-4">{loadError || "Loading…"}</p>;
  }

  function imagesFooter(key) {
    return (
      <>
        {/* Scoped to this card's own key, not the shared imagesSaving flag:
            the backend retries a conflicting write (see
            AgentSettingsStore.updateConfigMapData), so a save on another
            card no longer needs to block this one's button too. */}
        <Button onClick={() => handleSaveImages(key)} disabled={imagesSaving && imagesFeedbackKey === key}>
          {imagesSaving && imagesFeedbackKey === key ? "Saving…" : "Save"}
        </Button>
        {imagesFeedbackKey === key && imagesJustSaved && !imagesError && (
          <span className="text-sm text-muted-foreground">Saved.</span>
        )}
        {imagesFeedbackKey === key && imagesError && <span className="text-sm text-destructive">{imagesError}</span>}
      </>
    );
  }

  function labelsFooter(key) {
    return (
      <>
        <Button onClick={() => handleSaveLabelOnly(key)} disabled={labelsSaving && labelsFeedbackKey === key}>
          {labelsSaving && labelsFeedbackKey === key ? "Saving…" : "Save"}
        </Button>
        {labelsFeedbackKey === key && labelsJustSaved && !labelsError && (
          <span className="text-sm text-muted-foreground">Saved.</span>
        )}
        {labelsFeedbackKey === key && labelsError && <span className="text-sm text-destructive">{labelsError}</span>}
      </>
    );
  }

  // Hex label field shown inside every capability card -- not a separate
  // tile, since it's just one more fleet-wide setting of that capability
  // (see HarnessCapabilitiesSection's own doc comment above).
  function hexLabelField(field) {
    return (
      <Field label="Hex label">
        <Input value={labels[field]} maxLength={MAX_HEX_LABEL_LEN} onChange={(e) => updateLabel(field, e.target.value)} />
      </Field>
    );
  }

  function skillFooter(key) {
    return (
      <>
        <Button onClick={handleSaveSkills} disabled={skillsSaving}>
          {skillsSaving ? "Saving…" : "Save"}
        </Button>
        <Button variant="ghost" onClick={() => revertSkill(key)} disabled={!skills[key].isOverride}>
          Revert to default
        </Button>
        {skillsJustSaved && !skillsError && <span className="text-sm text-muted-foreground">Saved.</span>}
        {skillsError && <span className="text-sm text-destructive">{skillsError}</span>}
      </>
    );
  }

  function sandboxFooter() {
    return (
      <>
        <Button onClick={handleSaveSandbox} disabled={sandboxSaving}>
          {sandboxSaving ? "Saving…" : "Save"}
        </Button>
        {sandboxJustSaved && !sandboxError && <span className="text-sm text-muted-foreground">Saved.</span>}
        {sandboxError && <span className="text-sm text-destructive">{sandboxError}</span>}
      </>
    );
  }

  function skillEditor(key) {
    const current = parseSkill(skills[key].content);
    return (
      <div className="space-y-3 max-w-2xl">
        <Field label="Name">
          <Input value={current.name} onChange={(e) => updateSkillField(key, "name", e.target.value)} />
        </Field>
        <Field label="Description">
          <Input value={current.description} onChange={(e) => updateSkillField(key, "description", e.target.value)} />
        </Field>
        <label className="block text-sm">
          <span className="font-medium text-foreground">Body (Markdown)</span>
          <div className="mt-1">
            <Textarea
              className="w-full h-48 resize-y"
              value={current.body}
              onChange={(e) => updateSkillField(key, "body", e.target.value)}
            />
          </div>
        </label>
      </div>
    );
  }

  function cardTitle(key, fallback) {
    const name = parseSkill(skills[key].content).name;
    return name || fallback;
  }

  return (
    <div>
      <p className="text-xs text-muted-foreground mb-3 leading-relaxed">
        Fleet-wide settings for each optional capability an instance can enable, toggled in the New Instance dialog --
        and, for every capability that has one, the SKILL.md it teaches the agent with, right alongside its settings.
      </p>
      <div className="space-y-4">
        <SettingsTile
          title={
            <span className="inline-flex items-center gap-2">
              {cardTitle("buildkitd", "Buildkitd")}
              <span className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground bg-muted px-2 py-0.5 rounded-full">
                Buildkitd
              </span>
            </span>
          }
          description="Builds container images on the agent's behalf (Docker build capability) -- its own Deployment+Service in the instance's namespace."
          footer={view.buildkitd === "settings" ? imagesFooter("buildkitd") : skillFooter("buildkitd")}
          headerRight={
            <ViewToggle value={view.buildkitd} onChange={(v) => setCardView("buildkitd", v)} />
          }
        >
          {view.buildkitd === "settings" ? (
            <div className="space-y-4">
              <div className="grid grid-cols-2 sm:grid-cols-3 gap-4 max-w-2xl">
                <Field label="Repository">
                  <Input value={images.buildkitRepository} onChange={(e) => updateImage("buildkitRepository", e.target.value)} />
                </Field>
                <Field label="Tag" hint="In rootless mode the -rootless variant of this tag is used.">
                  <Input value={images.buildkitTag} onChange={(e) => updateImage("buildkitTag", e.target.value)} />
                </Field>
                {hexLabelField("buildkitLabel")}
              </div>
              <div className="grid grid-cols-2 sm:grid-cols-4 gap-4 max-w-2xl">
                <Field label="CPU request">
                  <Input value={resources.buildkitRequestsCpu} onChange={(e) => updateResource("buildkitRequestsCpu", e.target.value)} />
                </Field>
                <Field label="Memory request">
                  <Input value={resources.buildkitRequestsMemory} onChange={(e) => updateResource("buildkitRequestsMemory", e.target.value)} />
                </Field>
                <Field label="CPU limit">
                  <Input value={resources.buildkitLimitsCpu} onChange={(e) => updateResource("buildkitLimitsCpu", e.target.value)} />
                </Field>
                <Field label="Memory limit">
                  <Input value={resources.buildkitLimitsMemory} onChange={(e) => updateResource("buildkitLimitsMemory", e.target.value)} />
                </Field>
              </div>
            </div>
          ) : (
            skillEditor("buildkitd")
          )}
        </SettingsTile>

        <SettingsTile
          title={
            <span className="inline-flex items-center gap-2">
              {cardTitle("registry", "Registry")}
              <span className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground bg-muted px-2 py-0.5 rounded-full">
                Registry
              </span>
            </span>
          }
          description="Disposable in-cluster push target for buildkitd when no external registry is configured -- its own Deployment+Service in the instance's namespace."
          footer={view.registry === "settings" ? imagesFooter("registry") : skillFooter("registry")}
          headerRight={<ViewToggle value={view.registry} onChange={(v) => setCardView("registry", v)} />}
        >
          {view.registry === "settings" ? (
            <div className="space-y-4">
              <div className="grid grid-cols-2 sm:grid-cols-3 gap-4 max-w-2xl">
                <Field label="Repository">
                  <Input value={images.registryRepository} onChange={(e) => updateImage("registryRepository", e.target.value)} />
                </Field>
                <Field label="Tag">
                  <Input value={images.registryTag} onChange={(e) => updateImage("registryTag", e.target.value)} />
                </Field>
                {hexLabelField("registryLabel")}
              </div>
              <div className="grid grid-cols-2 sm:grid-cols-3 gap-4 max-w-2xl">
                <Field label="CPU request">
                  <Input value={resources.registryRequestsCpu} onChange={(e) => updateResource("registryRequestsCpu", e.target.value)} />
                </Field>
                <Field label="Memory request">
                  <Input value={resources.registryRequestsMemory} onChange={(e) => updateResource("registryRequestsMemory", e.target.value)} />
                </Field>
                <Field label="Memory limit">
                  <Input value={resources.registryLimitsMemory} onChange={(e) => updateResource("registryLimitsMemory", e.target.value)} />
                </Field>
              </div>
            </div>
          ) : (
            skillEditor("registry")
          )}
        </SettingsTile>

        <SettingsTile
          title="code-server"
          description="The optional browser-based VS Code IDE -- a container in the agent's own pod. No skill of its own: it's an alternate UI for a human, not something the agent itself calls."
          footer={imagesFooter("codeServer")}
        >
          <div className="space-y-4">
            <div className="grid grid-cols-2 sm:grid-cols-3 gap-4 max-w-2xl">
              <Field label="Repository">
                <Input value={images.codeServerRepository} onChange={(e) => updateImage("codeServerRepository", e.target.value)} />
              </Field>
              <Field label="Tag">
                <Input value={images.codeServerTag} onChange={(e) => updateImage("codeServerTag", e.target.value)} />
              </Field>
              {hexLabelField("codeServerLabel")}
            </div>
            <div className="grid grid-cols-2 sm:grid-cols-3 gap-4 max-w-2xl">
              <Field label="CPU request">
                <Input value={resources.codeServerRequestsCpu} onChange={(e) => updateResource("codeServerRequestsCpu", e.target.value)} />
              </Field>
              <Field label="Memory request">
                <Input value={resources.codeServerRequestsMemory} onChange={(e) => updateResource("codeServerRequestsMemory", e.target.value)} />
              </Field>
              <Field label="Memory limit">
                <Input value={resources.codeServerLimitsMemory} onChange={(e) => updateResource("codeServerLimitsMemory", e.target.value)} />
              </Field>
            </div>
          </div>
        </SettingsTile>

        <SettingsTile
          title={
            <span className="inline-flex items-center gap-2">
              {cardTitle("browser", "Browser")}
              <span className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground bg-muted px-2 py-0.5 rounded-full">
                Browser
              </span>
            </span>
          }
          description="A real Chromium browser in the agent's own pod -- a human watches/drives it over a web view, and the agent drives the same browser over CDP (localhost:9222), guided by the skill here."
          footer={view.browser === "settings" ? imagesFooter("browser") : skillFooter("browser")}
          headerRight={<ViewToggle value={view.browser} onChange={(v) => setCardView("browser", v)} />}
        >
          {view.browser === "settings" ? (
            <div className="space-y-4">
              <div className="grid grid-cols-2 sm:grid-cols-3 gap-4 max-w-2xl">
                <Field label="Repository">
                  <Input value={images.browserRepository} onChange={(e) => updateImage("browserRepository", e.target.value)} />
                </Field>
                <Field label="Tag">
                  <Input value={images.browserTag} onChange={(e) => updateImage("browserTag", e.target.value)} />
                </Field>
                {hexLabelField("browserLabel")}
              </div>
              <div className="grid grid-cols-2 sm:grid-cols-3 gap-4 max-w-2xl">
                <Field label="CPU request">
                  <Input value={resources.browserRequestsCpu} onChange={(e) => updateResource("browserRequestsCpu", e.target.value)} />
                </Field>
                <Field label="Memory request">
                  <Input value={resources.browserRequestsMemory} onChange={(e) => updateResource("browserRequestsMemory", e.target.value)} />
                </Field>
                <Field label="Memory limit">
                  <Input value={resources.browserLimitsMemory} onChange={(e) => updateResource("browserLimitsMemory", e.target.value)} />
                </Field>
              </div>
            </div>
          ) : (
            skillEditor("browser")
          )}
        </SettingsTile>

        <SettingsTile
          title={
            <span className="inline-flex items-center gap-2">
              {cardTitle("k8s-sandbox", "Kubernetes sandbox")}
              <span className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground bg-muted px-2 py-0.5 rounded-full">
                Kubernetes sandbox
              </span>
            </span>
          }
          description="Ceiling applied to every instance's optional Kubernetes sandbox namespace (scoped access via the agenthive-sandbox ClusterRole to a separate namespace, for deploying/testing manifests). No image of its own -- a namespace + RBAC + quota."
          footer={view["k8s-sandbox"] === "settings" ? sandboxFooter() : skillFooter("k8s-sandbox")}
          headerRight={
            <ViewToggle value={view["k8s-sandbox"]} onChange={(v) => setCardView("k8s-sandbox", v)} />
          }
        >
          {view["k8s-sandbox"] === "settings" ? (
            <div className="space-y-4">
              <div className="grid grid-cols-2 sm:grid-cols-3 gap-4">
                <Field label="Max pods">
                  <Input value={sandbox.quotaMaxPods} onChange={(e) => updateSandbox("quotaMaxPods", e.target.value)} />
                </Field>
                <Field label="Max PVCs">
                  <Input value={sandbox.quotaMaxPvcs} onChange={(e) => updateSandbox("quotaMaxPvcs", e.target.value)} />
                </Field>
                <Field label="CPU requests">
                  <Input value={sandbox.quotaCpuRequests} onChange={(e) => updateSandbox("quotaCpuRequests", e.target.value)} />
                </Field>
                <Field label="Memory requests">
                  <Input
                    value={sandbox.quotaMemoryRequests}
                    onChange={(e) => updateSandbox("quotaMemoryRequests", e.target.value)}
                  />
                </Field>
                <Field label="Memory limits">
                  <Input value={sandbox.quotaMemoryLimits} onChange={(e) => updateSandbox("quotaMemoryLimits", e.target.value)} />
                </Field>
                <Field label="Storage requests">
                  <Input
                    value={sandbox.quotaStorageRequests}
                    onChange={(e) => updateSandbox("quotaStorageRequests", e.target.value)}
                  />
                </Field>
                {hexLabelField("k8sSandboxLabel")}
              </div>
              <Field label="Pod security level">
                <select
                  className="flex h-9 w-full rounded-md border border-input bg-background px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                  value={sandbox.podSecurityLevel || "restricted"}
                  onChange={(e) => updateSandbox("podSecurityLevel", e.target.value)}
                >
                  <option value="restricted">restricted (default)</option>
                  <option value="baseline">baseline</option>
                </select>
              </Field>
              {sandbox.podSecurityLevel === "baseline" && (
                <div className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-200">
                  baseline lets agent pods run as root and add capabilities; use only if a workload you need can't meet
                  restricted.
                </div>
              )}
              <label className="flex items-center gap-2 text-sm">
                <Checkbox
                  checked={sandbox.autoDeleteNamespace}
                  onCheckedChange={(v) => updateSandbox("autoDeleteNamespace", v === true)}
                />
                Automatically delete the sandbox namespace (and everything deployed into it) when its instance is
                deleted
              </label>
            </div>
          ) : (
            skillEditor("k8s-sandbox")
          )}
        </SettingsTile>

        <BuildkitIsolationTile />

        <SettingsTile
          title={
            <span className="inline-flex items-center gap-2">
              {cardTitle("k8s-awareness", "Kubernetes awareness")}
              <span className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground bg-muted px-2 py-0.5 rounded-full">
                Kubernetes awareness
              </span>
            </span>
          }
          description="Purely informational -- no Deployment, container, or RBAC of its own. Just a skill telling the agent its own hosting is a Kubernetes pod, not Docker Compose or a VM."
          footer={view["k8s-awareness"] === "settings" ? labelsFooter("k8s-awareness") : skillFooter("k8s-awareness")}
          headerRight={
            <ViewToggle value={view["k8s-awareness"]} onChange={(v) => setCardView("k8s-awareness", v)} />
          }
        >
          {view["k8s-awareness"] === "settings" ? (
            <div className="grid grid-cols-2 sm:grid-cols-3 gap-4 max-w-2xl">{hexLabelField("k8sAwarenessLabel")}</div>
          ) : (
            skillEditor("k8s-awareness")
          )}
        </SettingsTile>

        <SettingsTile
          title="Terminal"
          description="The agent's ttyd+tmux terminal in the browser. Always on for Claude Code and Codex CLI, where it's the pod's only UI. Optional for opencode, where it runs the bare opencode TUI (the instance's opencode terminal toggle). This hex label is used on the Hive map for every agent type. No image or skill of its own."
          footer={labelsFooter("terminal")}
        >
          <div className="grid grid-cols-2 sm:grid-cols-3 gap-4 max-w-2xl">{hexLabelField("terminalLabel")}</div>
        </SettingsTile>
      </div>
    </div>
  );
}

// Small Settings/Skill pill switch shown in a capability card's header,
// for the capabilities that have a skill to switch to.
function ViewToggle({ value, onChange }) {
  return (
    <div className="inline-flex items-center rounded-full border border-border p-0.5 shrink-0">
      {["settings", "skill"].map((v) => (
        <button
          key={v}
          type="button"
          onClick={() => onChange(v)}
          className={cn(
            "rounded-full px-3 py-1 text-xs font-semibold capitalize transition-colors",
            value === v ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:text-foreground"
          )}
        >
          {v}
        </button>
      ))}
    </div>
  );
}

// The three skills a capability can ship (see
// internal/instances/capabilities.go's SkillProvider) -- fixed and
// structural, same reasoning HarnessCapabilitiesSection above hardcodes
// its four cards instead of fetching a list. code-server isn't here: it's
// an alternate UI for a human, not something the agent itself calls, so
// it isn't a SkillProvider.
const SKILLS = [
  { key: "buildkitd", capability: "Buildkitd" },
  { key: "registry", capability: "Registry" },
  { key: "browser", capability: "Browser" },
  { key: "k8s-sandbox", capability: "Kubernetes sandbox" },
  { key: "k8s-awareness", capability: "Kubernetes awareness" },
];

// Every skill's content (see AgentSettingsStore.HarnessSkill) is one
// opaque string as far as the backend is concerned -- frontmatter
// (name/description) plus a Markdown body, exactly what gets mounted as
// SKILL.md. Splitting/reassembling those three fields for the editor
// below happens entirely here, client-side, so the backend never needs a
// real YAML/frontmatter parser for what's otherwise just two lines of
// plain text.
const FRONTMATTER_RE = /^---\n([\s\S]*?)\n---\n?([\s\S]*)$/;

function parseSkill(content) {
  const m = (content || "").match(FRONTMATTER_RE);
  if (!m) return { name: "", description: "", body: content || "" };
  const nameMatch = m[1].match(/^name:\s*(.*)$/m);
  const descMatch = m[1].match(/^description:\s*(.*)$/m);
  return {
    name: nameMatch ? nameMatch[1] : "",
    description: descMatch ? descMatch[1] : "",
    body: m[2].replace(/^\n+/, ""),
  };
}

function buildSkillContent({ name, description, body }) {
  return `---\nname: ${name}\ndescription: ${description}\n---\n\n${body}`;
}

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
