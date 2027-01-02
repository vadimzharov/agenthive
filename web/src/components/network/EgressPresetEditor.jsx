import React, { useEffect, useMemo, useState } from "react";
import YAML from "yaml";
import { ArrowLeft, Check, CircleAlert } from "lucide-react";
import { Button } from "../ui/button";
import { Input, Textarea } from "../ui/input";
import { Field } from "../ui/label";
import { Card } from "../ui/card";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "../ui/select";
import { ConfirmDialog } from "../ui/confirm-dialog";
import { AskHelperControl } from "../helper/AskHelperControl.jsx";
import { formatNoProxy, noProxyError, parseNoProxy } from "./egressProxyFields.js";
import {
  summarizeEgressRules,
  summarizeHosts,
  ruleExamples,
  hostExample,
  validateHostsLimits,
} from "./egressRuleSummary";

function getSpec(preset) { return preset?.spec || preset || {}; }
function getName(preset) { return preset?.metadata?.name || preset?.name || ""; }
function getStatus(preset) { return preset?.preset?.status || preset?.status || preset?.preset || preset || {}; }

export function EgressPresetEditor({ preset, onCancel, onSave, onCreateHelper, ciliumAvailable }) {
  const source = getSpec(preset);
  const initialName = getName(preset);
  const [name, setName] = useState(initialName);
  const [displayName, setDisplayName] = useState(source.displayName || "");
  const [description, setDescription] = useState(source.description || "");
  const [attach, setAttach] = useState(source.attach || "optional");
  const [rulesText, setRulesText] = useState(
    YAML.stringify(source.egress || []),
  );
  const [hostsText, setHostsText] = useState(
    YAML.stringify(source.hosts || []),
  );
  const [noProxy, setNoProxy] = useState(formatNoProxy(source.noProxy)); // the text as typed
  const namesError = noProxyError(parseNoProxy(noProxy));
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState(null);
  const [attachConfirm, setAttachConfirm] = useState(false);
  const [saveConfirm, setSaveConfirm] = useState(false);
  const [pendingAttach, setPendingAttach] = useState(null);

  let rules = null;
  try {
    rules = YAML.parse(rulesText);
  } catch {
    /* Shown below with parser details. */
  }

  let hosts = null;
  try {
    // An empty box means no host names.
    hosts = YAML.parse(hostsText) ?? [];
  } catch {
    /* Shown below with parser details. */
  }

  const summaries = useMemo(
    () => [
      ...(Array.isArray(rules) ? summarizeEgressRules(rules) : []),
      ...(ciliumAvailable && Array.isArray(hosts) ? summarizeHosts(hosts) : []),
    ],
    [rulesText, hostsText, ciliumAvailable],
  );

  const hostErrors = useMemo(() => {
    if (!Array.isArray(hosts)) return [];
    if (!ciliumAvailable) {
      // Never drop an existing preset's host names silently: the server
      // refuses them without Cilium, so the admin removes them explicitly.
      return hosts.length ? ["This preset has host names, which need Cilium. Remove them to save it."] : [];
    }
    return validateHostsLimits(hosts);
  }, [hostsText, ciliumAvailable]);

  useEffect(() => {
    setResult(null);
  }, [rulesText]);

  async function submit(nextAttach = attach) {
    setSaving(true);
    setError("");
    setResult(null);
    try {
      if (!Array.isArray(rules)) {
        throw new Error("Egress rules must be a YAML list.");
      }
      if (!Array.isArray(hosts)) {
        throw new Error("Host rules must be a YAML list or empty.");
      }
      const payload = {
        metadata: { name },
        spec: {
          displayName,
          description,
          attach: nextAttach,
          egress: rules,
          hosts,
          noProxy: parseNoProxy(noProxy),
        },
      };
      const saved = await onSave(initialName, payload);
      setResult(saved);
    } catch (e) {
      setError(e.message);
      if (e.status === 422) {
        setResult(e.body || null);
      }
    } finally {
      setSaving(false);
    }
  }

  function changeAttach(value) {
    if (value !== attach) {
      setPendingAttach(value);
      setAttachConfirm(true);
    }
  }

  const conditions = getStatus(result).conditions || [];
  const warnings = result?.warnings || [];
  const serverError = result?.error || "";

  return (
    <div className="space-y-5">
      <nav aria-label="Breadcrumb" className="text-xs text-muted-foreground"><button className="hover:underline" onClick={onCancel}>Network</button> › <button className="hover:underline" onClick={onCancel}>Egress presets</button> › {displayName || name || "New preset"}</nav>
      <div className="flex items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-3">
        <Button variant="ghost" size="sm" onClick={onCancel}>
          <ArrowLeft className="h-4 w-4" /> Presets
        </Button>
        <div><h2 className="text-lg font-semibold">{initialName ? displayName || initialName : "New egress preset"}</h2>{initialName && <p className="text-xs text-muted-foreground"><code>{initialName}</code>{preset?.usedBy?.length != null ? ` · used by ${preset.usedBy.length} agents` : ""}</p>}</div>
        </div>
        <AskHelperControl isAdmin onCreateHelper={onCreateHelper} placeID="network/preset-editor" conversationKey={`preset-${initialName || "new"}`} values={{ presetName: name || "New preset", attachMode: attach, rules: rulesText, hostnames: hostsText, message: error || serverError }} />
      </div>

      <div className="grid gap-5 xl:grid-cols-[minmax(0,1fr)_20rem]">
        <Card className="p-5 space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Name">
              <Input
                value={name}
                onChange={(e) => setName(e.target.value)}
                disabled={!!initialName}
                placeholder="my-service"
              />
            </Field>
            <Field label="Display name">
              <Input
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                placeholder="My service"
              />
            </Field>
          </div>

          <Field label="Description">
            <Input
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="What this preset allows"
            />
          </Field>

          <Field label="Attach mode">
            <div className="inline-flex rounded-md border border-border p-1" role="group" aria-label="Attach mode">
              {["required", "default", "optional"].map((mode) => (
                <Button key={mode} type="button" size="sm" variant={attach === mode ? "default" : "ghost"} onClick={() => changeAttach(mode)}>{mode[0].toUpperCase() + mode.slice(1)}</Button>
              ))}
            </div>
            <p className="mt-2 text-xs text-muted-foreground">{attach === "required" ? "Every agent receives this preset; owners can’t remove it." : attach === "default" ? "New agents start with this preset selected; owners can remove it." : "Owners can choose whether to add this preset."}</p>
          </Field>

          <div className="space-y-2">
            <div className="rounded-lg border border-border p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div><label className="text-sm font-medium">Rules</label><p className="text-xs text-muted-foreground">Standard Kubernetes NetworkPolicy, any network plugin</p></div>
              <div className="flex flex-wrap gap-1">
                {Object.entries(ruleExamples()).map(([label, example]) => (
                  <Button
                    key={label}
                    type="button"
                    variant="secondary"
                    size="sm"
                    onClick={() =>
                      setRulesText((old) =>
                        YAML.stringify([
                          ...(YAML.parse(old) || []),
                          example,
                        ]),
                      )
                    }
                  >
                    Insert example: {label}
                  </Button>
                ))}
              </div>
            </div>
            <Textarea
              rows={15}
              value={rulesText}
              onChange={(e) => setRulesText(e.target.value)}
              spellCheck="false"
              className="min-h-72 font-mono text-xs"
            />
            </div>
          </div>

          <div className="space-y-2">
            <div className="rounded-lg border border-border p-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <div className="flex items-center gap-2">
                    <label className="text-sm font-medium">Host names</label>
                    <span className="rounded bg-emerald-500/10 px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-emerald-600">Cilium only</span>
                  </div>
                  {ciliumAvailable ? (
                    <p className="text-xs text-muted-foreground">
                      Enforced by Cilium, detected on this cluster. Rendered as a CiliumNetworkPolicy with <code className="text-[10px]">toFQDNs</code>.
                    </p>
                  ) : (
                    <p className="text-xs text-muted-foreground">
                      Host names need Cilium, which isn&apos;t detected on this cluster.
                    </p>
                  )}
                </div>
                {!ciliumAvailable && Array.isArray(hosts) && hosts.length > 0 && (
                  <Button type="button" variant="secondary" size="sm" onClick={() => setHostsText("[]")}>
                    Remove host names
                  </Button>
                )}
                {ciliumAvailable && (
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    onClick={() =>
                      setHostsText((old) =>
                        YAML.stringify([
                          ...(YAML.parse(old) || []),
                          hostExample(),
                        ]),
                      )
                    }
                  >
                    Host name example
                  </Button>
                )}
              </div>
              <Textarea
                rows={6}
                value={hostsText}
                onChange={(e) => setHostsText(e.target.value)}
                disabled={!ciliumAvailable}
                spellCheck="false"
                placeholder={ciliumAvailable ? "- names: [api.github.com, &quot;*.githubusercontent.com&quot;]\n  ports: [{protocol: TCP, port: 443}]" : "Host names require Cilium"}
                className="min-h-[8rem] font-mono text-xs"
              />
              {ciliumAvailable && (
                <p className="mt-1 text-xs text-muted-foreground">
                  <code className="text-[10px]">*.example.com</code> matches one label (<code className="text-[10px]">api.example.com</code>), not <code className="text-[10px]">a.b.example.com</code> or <code className="text-[10px]">example.com</code>.
                </p>
              )}
            </div>
          </div>

          <div className="space-y-2">
            <label htmlFor="preset-no-proxy" className="block text-sm font-medium">Skip the proxy for <small className="font-normal text-muted-foreground">(NO_PROXY, optional)</small></label>
            <Input id="preset-no-proxy" value={noProxy} onChange={(event) => setNoProxy(event.target.value)} placeholder="git.corp.example, .internal.example" spellCheck={false} autoCapitalize="off"
              aria-describedby="preset-no-proxy-help" aria-invalid={namesError ? true : undefined} className="font-mono text-xs" />
            {namesError && <p role="alert" className="break-words text-xs text-orange-400">{namesError}</p>}
            <p id="preset-no-proxy-help" className="text-xs text-muted-foreground">Names behind these addresses. Agents on the proxy connect to them directly when they have this preset. Agents that run already get a changed list at their next restart.</p>
          </div>

          <div className="min-h-5 text-sm">
            {error && (
              <p role="alert" className="text-destructive">
                {error}
              </p>
            )}
            {rules === null && rulesText && (
              <p className="text-destructive">
                Invalid YAML. Fix the syntax to see a rule summary.
              </p>
            )}
            {rules === null && !rulesText && (
              <p className="text-destructive">
                Egress rules must be a YAML list.
              </p>
            )}
            {ciliumAvailable && hosts === null && hostsText && (
              <p className="text-destructive">
                Invalid YAML in host names. Fix the syntax to see a summary.
              </p>
            )}
            {hostErrors.length > 0 && (
              <ul className="list-disc pl-4 text-destructive">
                {hostErrors.map((e, i) => (
                  <li key={i}>{e}</li>
                ))}
              </ul>
            )}
          </div>

          <div className="flex justify-end gap-2 border-t border-border pt-4">
            <Button type="button" variant="secondary" onClick={onCancel}>
              Cancel
            </Button>
            <Button
              onClick={() => setSaveConfirm(true)}
              disabled={saving || !name.trim() || !displayName.trim() || hostErrors.length > 0 || !!namesError}
            >
              {saving ? "Saving…" : "Save preset"}
            </Button>
          </div>
        </Card>

        <Card className="p-5 h-fit">
          <h3 className="font-semibold">Allows</h3>
          <p className="mt-1 mb-4 text-xs text-muted-foreground">
            Readable summary of the rules you entered.
          </p>
          {summaries.length ? (
            <ul className="space-y-2 text-sm">
              {summaries.map((line, i) => (
                <li key={i}>{line}</li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-muted-foreground">
              No egress rules yet.
            </p>
          )}

          <div className="mt-5 border-t border-border pt-4">
            <h3 className="font-semibold">Checks</h3>
            {result ? (
              <div className="mt-2 space-y-1 text-sm">
                {serverError && (
                  <p className="text-destructive">
                    <CircleAlert className="inline h-4 w-4 mr-1" />
                    {serverError}
                  </p>
                )}
                {warnings.length > 0 &&
                  warnings.map((w, i) => (
                    <p key={i} className="text-amber-500">
                      <CircleAlert className="inline h-4 w-4 mr-1" />
                      <strong>{w.split(/(?<=[.!?])\s/)[0]}</strong>{w.includes(" ") ? ` ${w.split(/(?<=[.!?])\s/).slice(1).join(" ")}` : ""}
                    </p>
                  ))}
                {conditions.length > 0 &&
                  conditions.map((c) => (
                    <p
                      key={c.type}
                      className={
                        c.status === "False"
                          ? "text-destructive"
                          : c.status === "True"
                            ? "text-emerald-500"
                            : "text-amber-500"
                      }
                    >
                      {c.status === "True" ? (
                        <Check className="inline h-4 w-4 mr-1" />
                      ) : (
                        <CircleAlert className="inline h-4 w-4 mr-1" />
                      )}
                      {c.message || c.reason}
                    </p>
                  ))}
                {serverError === "" &&
                  warnings.length === 0 &&
                  conditions.length === 0 && (
                    <p className="text-muted-foreground">
                      <Check className="inline h-4 w-4 text-emerald-500 mr-1" />
                      Server checks passed. No warnings reported.
                    </p>
                  )}
              </div>
            ) : (
              <p className="mt-2 text-sm text-muted-foreground">
                Checks and warnings appear after saving.
              </p>
            )}
          </div>

          <div className="mt-5 border-t border-border pt-4"><h3 className="font-semibold">Applies to</h3><p className="mt-2 text-sm text-muted-foreground">{attach === "required" ? "Every agent" : attach === "default" ? "New agents by default" : "Agents whose owners choose this preset"}</p></div>

        </Card>
      </div>

      <ConfirmDialog
        open={attachConfirm}
        onOpenChange={setAttachConfirm}
        title="Change attach mode?"
        description={getAttachModeDescription(attach, pendingAttach)}
        confirmLabel="Apply change"
        destructive={false}
        onConfirm={async () => {
          setAttach(pendingAttach);
          await submit(pendingAttach);
        }}
      />

      <ConfirmDialog
        open={saveConfirm}
        onOpenChange={setSaveConfirm}
        title={`Save ${displayName || name}?`}
        description={<>Saving applies this preset to the agents that use it. Changes take effect immediately without restarting agents. Applies to open connections too: on Cilium, connections the new rules don’t allow are cut within seconds; with other network plugins, existing connections may continue until they close.{preset?.usedBy?.length > 0 && <p className="mt-2">Affected agents: {preset.usedBy.join(", ")}</p>}</>}
        confirmLabel="Save and apply"
        destructive={false}
        onConfirm={() => submit()}
      />
    </div>
  );
}

function getAttachModeDescription(current, next) {
  if (next === "required") {
    return (
      "Every agent gets this preset now."
    );
  }
  if (current === "required" && (next === "optional" || next === "default")) {
    return "Removed from agents that didn't choose it explicitly.";
  }
  if (next === "default") {
    return (
      "New agents only: this preset is preselected."
    );
  }
  return `Changing this preset to ${next} affects which agents receive it. Continue?`;
}
