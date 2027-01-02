import React, { useCallback, useEffect, useState } from "react";
import { api } from "../../lib/api";
import { summarizeEgressRules, summarizeHosts } from "../network/egressRuleSummary.js";
import { presetCondition, presetIsInvalid } from "../network/egressPresetHelpers.js";
import { formatRequirement } from "./requirementFormat.js";
import { NetworkDiagram } from "../network/diagram/NetworkDiagram.jsx";
import { AgentAccessEditor } from "./AgentAccessEditor.jsx";
import { AgentProxySection, ProxyPendingBanner } from "./AgentProxySection.jsx";
import { accessApplied } from "./agentAccess.js";

// Source label for a preset's origin.
function sourceLabel(source) {
  switch (source) {
    case "required": return "required";
    case "default": return "default";
    case "chosen": return "optional";
    default: return source;
  }
}

// Renders a single rule row (arrow, description, source label).
function RuleRow({ what, source }) {
  return (
    <div className="flex items-baseline gap-2.5 text-xs leading-relaxed">
      <span className="text-muted-foreground shrink-0">→</span>
      <span className="min-w-0 flex-1">{what}</span>
      {source && (
        <span className="shrink-0 text-[11px] text-muted-foreground">{source}</span>
      )}
    </div>
  );
}

// Renders a group of rules with a title and description.
function RuleGroup({ title, description, children }) {
  return (
    <div className="grid grid-cols-[180px_1fr] gap-3.5 px-4 py-2.5 border-t border-border text-xs">
      <div className="text-muted-foreground">
        <div className="text-[12.5px] font-medium text-foreground mb-0.5">{title}</div>
        {description && <div>{description}</div>}
      </div>
      <div className="space-y-0.5">{children}</div>
    </div>
  );
}

// Renders a namespace block (Agent, Sandbox, or Build).
function NamespaceBlock({ title, namespace, subtitle, children }) {
  return (
    <div className="rounded-lg border border-border bg-card">
      <div className="flex items-center gap-2.5 border-b border-border px-4 py-2.5">
        <span className="text-sm font-semibold">{title}</span>
        {namespace && <span className="font-mono text-xs text-muted-foreground">{namespace}</span>}
        {subtitle && <span className="text-xs text-muted-foreground">{subtitle}</span>}
      </div>
      {children}
    </div>
  );
}

// Renders the top-level apply status.
function ApplyStatus({ applied }) {
  if (!applied) return null;
  if (applied.status === "True") {
    return (
      <div className="flex items-center gap-2 px-4 py-2 text-xs text-emerald-400 border-t border-border">
        <span className="inline-block h-1.5 w-1.5 rounded-full bg-emerald-400" />
        Applied
      </div>
    );
  }
  return (
    <div className="flex items-center gap-2 px-4 py-2 text-xs text-red-300 border-t border-border">
      <span className="inline-block h-1.5 w-1.5 rounded-full bg-red-400" />
      {applied.message || "Failed"} — retrying
    </div>
  );
}

/* ---- Restricted content ---- */

// Renders the Restricted-mode content.
function RestrictedContent({ network, presets, capabilities, onEdit }) {
  const {
    namespaces = [],
    effectivePresets = [],
    buildEgress = [],
    childrenList = [],
    requirements = [],
    applied,
  } = network;

  // Build a lookup for preset summaries.
  const presetSummaries = {};
  (presets || []).forEach((p) => {
    const lines = [
      ...summarizeEgressRules(p.spec?.egress || []),
      ...summarizeHosts(p.spec?.hosts || []),
    ];
    presetSummaries[p.metadata?.name] = lines;
  });

  // Separate effective presets by source.
  const requiredPresets = effectivePresets.filter((p) => p.source === "required");
  const chosenPresets = effectivePresets.filter((p) => p.source !== "required");

  // Separate requirements by workload.
  const agentRequirements = requirements.filter((r) => r.workload === "agent" || !r.workload);
  const buildRequirements = requirements.filter((r) => r.workload === "buildkit");

  // Map role-based namespaces from the new list shape.
  const nsMap = new Map();
  (namespaces || []).forEach((ns) => nsMap.set(ns.role, ns));
  const agentNs = nsMap.get("agent");
  const sandboxNs = nsMap.get("sandbox");
  const buildNs = nsMap.get("build");

  // Format preset rows for a group.
  function presetRows(presetList, showSummary = true) {
    return presetList.map((p) => {
      const summary = showSummary && presetSummaries[p.name]?.[0];
      const invalid = presetIsInvalid(presets?.find((pp) => pp.metadata?.name === p.name));
      return (
        <RuleRow
          key={p.name}
          what={
            <span>
              <strong>{p.displayName || p.name}</strong>
              {summary && <span className="text-muted-foreground"> {summary}</span>}
              {invalid && <span className="text-red-400 ml-2">(invalid)</span>}
            </span>
          }
          source={sourceLabel(p.source)}
        />
      );
    });
  }

  // Build egress preset rows.
  function buildEgressRows() {
    if (!buildEgress.length) return <RuleRow what="None" source="fleet default" />;
    return buildEgress.map((name) => {
      const summary = presetSummaries[name]?.[0];
      return (
        <RuleRow
          key={name}
          what={
            <span>
              <strong>{name}</strong>
              {summary && <span className="text-muted-foreground"> {summary}</span>}
            </span>
          }
          source="fleet default"
        />
      );
    });
  }

  // Children list rows.
  function childrenRows() {
    if (!childrenList.length) return <RuleRow what="Same as this agent's presets" />;
    return childrenList.map((name) => (
      <RuleRow key={name} what={<strong>{name}</strong>} />
    ));
  }

  const hasBuildkit = capabilities?.buildkit != null;
  const hasAgenthiveAccess = capabilities?.["agenthive-access"] != null;

  return (
    <div className="space-y-4">
      {/* Info banner */}
      <div className="flex items-start gap-2.5 rounded-lg border border-sky-500/30 bg-sky-500/10 px-3 py-2.5 text-xs text-sky-300">
        <span className="mt-0.5 shrink-0">
          <svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/></svg>
        </span>
        <div className="min-w-0 flex-1">
          {network.mode === "restricted" && <>Agent egress is <strong>Restricted</strong> on this AgentHive. </>}
          {network.egressProxy?.applied ? "Besides public hosts through the egress proxy, this" : "This"} agent can connect only to what’s listed here. Changes of its presets apply immediately; no restart needed.
        </div>
        {onEdit && (
          <button type="button" onClick={onEdit} className="shrink-0 rounded-md border border-border bg-background px-2.5 py-1 text-xs font-medium hover:bg-muted">
            Edit access
          </button>
        )}
      </div>

      {/* Agent namespace */}
      <NamespaceBlock title="Agent" namespace={agentNs?.name} subtitle="the agent pod, task Jobs, the clone Job">
        <RuleGroup title="Internal connections" description="What its capabilities need. Always allowed.">
          {agentRequirements.map((req, i) => {
            const { what, source } = formatRequirement(req);
            return <RuleRow key={i} what={what} source={source} />;
          })}
        </RuleGroup>
        {requiredPresets.length > 0 && (
          <RuleGroup title="Required by the admin" description="Every agent has these.">
            {presetRows(requiredPresets)}
          </RuleGroup>
        )}
        {chosenPresets.length > 0 && (
          <RuleGroup title="Chosen for this agent" description="By the owner, or preselected.">
            {presetRows(chosenPresets)}
          </RuleGroup>
        )}
        <ApplyStatus applied={applied} />
      </NamespaceBlock>

      {/* Sandbox namespace */}
      <NamespaceBlock title="Sandbox" namespace={sandboxNs?.name} subtitle="workloads the agent deploys">
        <RuleGroup title="Internal connections">
          <RuleRow what="pods in this namespace" source="same namespace" />
          <RuleRow what="cluster DNS · UDP/TCP 53" source="every agent" />
        </RuleGroup>
        <RuleGroup title="Presets" description="The same as the agent's.">
          {presetRows([...requiredPresets, ...chosenPresets], false)}
        </RuleGroup>
      </NamespaceBlock>

      {/* Build namespace (only if agent has buildkit) */}
      {hasBuildkit && (
        <NamespaceBlock title="Build" namespace={buildNs?.name} subtitle="BuildKit: base images and RUN steps">
          <RuleGroup title="Internal connections">
            <RuleRow what="cluster DNS · UDP/TCP 53" source="every agent" />
            {buildRequirements.map((req, i) => {
              const { what, source } = formatRequirement(req);
              return <RuleRow key={i} what={what} source={source} />;
            })}
          </RuleGroup>
          <RuleGroup title="Build egress" description="Reachable by the agent through RUN steps.">
            {buildEgressRows()}
          </RuleGroup>
        </NamespaceBlock>
      )}

      {/* Children list (only if agent has agenthive-access) */}
      {hasAgenthiveAccess && (
        <div className="rounded-lg border border-border bg-card px-4 py-3 text-xs">
          <div className="mb-2 font-medium text-[12.5px]">Egress presets children may use</div>
          {childrenRows()}
        </div>
      )}
    </div>
  );
}

// onEdit opens the edit dialog and onRestart the restart dialog; both are null
// for people who may not change the agent. onRefresh reads the agent again.
export function AgentNetworkTab({ instance, onEdit, onRestart, onRefresh }) {
  const [network, setNetwork] = useState(null);
  const [presets, setPresets] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [usesNpm, setUsesNpm] = useState(false);
  const [part, setPart] = useState("agent");
  const [preview, setPreview] = useState(null); // set while the access is edited
  const [savedDraft, setSavedDraft] = useState(null); // saved, but not applied yet
  const [message, setMessage] = useState("");
  const updatePreview = useCallback((change) => setPreview((current) => current && { ...current, ...change }), []);

  // After saving, the controller applies the rules within seconds. Read the
  // network again until it shows what was saved.
  useEffect(() => {
    if (!savedDraft) return undefined;
    let live = true;
    let tries = 0;
    let timer;
    const read = async () => {
      const next = await api.getInstanceNetwork(instance.spec.id).catch(() => null);
      if (!live) return;
      if (next) setNetwork(next);
      const done = accessApplied(next, savedDraft, presets);
      tries += 1;
      if (done || tries >= 15) setSavedDraft(null);
      else timer = setTimeout(read, 2000);
    };
    timer = setTimeout(read, 1500);
    return () => { live = false; clearTimeout(timer); };
  }, [savedDraft, presets, instance.spec.id]);

  // The agent switches to (or away from) the proxy when it restarts, which
  // someone may do elsewhere: look again while the switch is open.
  const switching = !!network?.egressProxy?.pending;
  useEffect(() => {
    if (!switching) return undefined;
    const timer = setInterval(() => { api.getInstanceNetwork(instance.spec.id).then(setNetwork).catch(() => {}); }, 5000);
    return () => clearInterval(timer);
  }, [switching, instance.spec.id]);

  useEffect(() => {
    let live = true;
    Promise.all([
      api.getInstanceNetwork(instance.spec.id).catch((err) => { throw err; }),
      api.listEgressPresets().catch(() => []),
      api.getAgentDefinitions().catch(() => []),
    ])
      .then(([net, presets, definitions]) => {
        if (live) {
          setNetwork(net);
          setPresets(presets || []);
          setUsesNpm((definitions || []).some((definition) => definition.agentType === instance.spec.agentType && definition.install?.npm));
          setError("");
        }
      })
      .catch((err) => {
        if (live) setError(err.message);
      })
      .finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [instance.spec.id, instance.spec.agentType]);

  if (loading) {
    return <p className="p-6 text-sm text-muted-foreground">Loading…</p>;
  }

  if (error && !network) {
    return <p className="p-6 text-sm text-destructive">Failed to load network info: {error}</p>;
  }

  // If the API call failed but we can still show something, degrade gracefully.
  if (!network) {
    return <p className="p-6 text-sm text-muted-foreground">Network details not available yet.</p>;
  }

  const savedDiagrams = network.diagrams || {};
  const diagrams = preview?.diagrams || savedDiagrams;
  const availableParts = ["agent", ...(diagrams.sandbox ? ["sandbox"] : []), ...(diagrams.build ? ["build"] : [])];
  const currentPart = availableParts.includes(part) ? part : "agent";
  const failed = network.applied?.status === "False";
  const applying = !!savedDraft || (network.mode === "restricted" && !network.applied);
  const status = preview ? "Preview, not saved" : applying ? "Rules being applied" : failed ? "Rules not applied" : "Rules applied";
  const subject = { sandbox: "This agent’s sandbox", build: "This agent’s build service" }[currentPart] || "This agent";
  const proxy = network.egressProxy;
  const isTask = instance.spec.mode === "task";
  // With egress Open and without the proxy there's nothing to choose here.
  const editable = onEdit && !isTask && (network.mode === "restricted" || (!!proxy && proxy.mode !== "off"));
  const limited = network.mode === "restricted" || !!proxy?.applied;
  const startEdit = () => { setMessage(""); setPreview({}); };
  const finishEdit = (draft, text) => { setPreview(null); setSavedDraft(draft); setMessage(text); onRefresh?.(); };
  return <div className="space-y-4 p-4 sm:p-6">
    {!isTask && <ProxyPendingBanner proxy={proxy} spec={instance.spec} onRestart={onRestart} />}
    {message && <p role="status" className="rounded-md border border-border bg-muted/40 px-4 py-3 text-sm">{message}</p>}
    <NetworkDiagram diagram={diagrams[currentPart]} savedDiagram={preview ? savedDiagrams[currentPart] : undefined} part={currentPart} parts={availableParts} onPartChange={setPart}
      subject={subject} centerLabel={instance.spec.name} ciliumAvailable={network.ciliumAvailable}
      presetNames={Object.fromEntries(presets.map((preset) => [preset.metadata?.name || preset.name, preset.spec?.displayName || preset.metadata?.name || preset.name]))}
      actions={editable && !preview && !savedDraft && <button type="button" onClick={startEdit} className="rounded-md border border-border px-3 py-1.5 text-xs hover:bg-muted">Edit access</button>}
      preview={!!preview} status={status} loading={!!preview?.loading}
      error={preview ? preview.error : failed && !applying ? `The current rules couldn’t be applied. ${network.applied.message || ""}` : ""} />
    {preview && <AgentAccessEditor instance={instance} network={network} presets={presets} onPreview={updatePreview} onCancel={() => setPreview(null)} onSaved={finishEdit} />}
    {!preview && <AgentProxySection network={network} presets={presets} capabilities={instance.spec.capabilities} />}
    {limited && <details className="rounded-lg border border-border bg-card"><summary className="cursor-pointer px-4 py-3 text-sm font-semibold">Show rules</summary><div className="border-t border-border p-4"><RestrictedContent network={network} presets={presets} capabilities={instance.spec.capabilities} onEdit={editable && !preview && !savedDraft ? startEdit : null} /></div></details>}
    {usesNpm && network.mode === "restricted" && !proxy?.applied && <p className="rounded-md border border-amber-500/40 bg-amber-500/5 p-3 text-sm">This agent's CLI is installed from npm at startup. If no allowed registry route is available, an administrator can use a digest-pinned agent image from the <a href="/images" className="underline">Images page</a>.</p>}
  </div>;
}
