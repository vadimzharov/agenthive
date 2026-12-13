import React, { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { summarizeEgressRules, summarizeHosts } from "../network/egressRuleSummary.js";
import { presetCondition, presetIsInvalid } from "../network/egressPresetHelpers.js";

// Source label for a preset's origin.
function sourceLabel(source) {
  switch (source) {
    case "required": return "required";
    case "default": return "default";
    case "chosen": return "optional";
    default: return source;
  }
}

// Source pill class for a preset's origin.
function sourcePillClass(source) {
  switch (source) {
    case "required": return "border-emerald-500/50 text-emerald-400";
    case "default": return "border-sky-500/50 text-sky-400";
    case "chosen": return "";
    default: return "";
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

// Renders the apply status for a namespace.
function ApplyStatus({ condition }) {
  if (!condition) return null;
  if (condition.status === "True") {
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
      {condition.message || "Failed"} — retrying
    </div>
  );
}

// Renders the Open-mode message.
function OpenMessage({ onEdit }) {
  return (
    <div className="space-y-4">
      <div className="rounded-lg border border-border bg-card p-4 text-sm text-muted-foreground">
        Agent egress is <strong className="text-foreground">Open</strong> on this AgentHive: this agent can connect anywhere the cluster network allows.
      </div>
      {onEdit && (
        <button type="button" onClick={onEdit} className="text-xs text-accent hover:underline">
          Edit presets
        </button>
      )}
    </div>
  );
}

// Renders the Restricted-mode content.
function RestrictedContent({ network, presets, onEdit }) {
  const { namespaces = {}, effectivePresets = [], buildEgress = [], childrenList = [], requirements = [] } = network;

  // Build a lookup for preset summaries.
  const presetSummaries = {};
  (presets || []).forEach((p) => {
    const lines = [
      ...summarizeEgressRules(p.spec?.egress || []),
      ...summarizeHosts(p.spec?.hosts || []),
    ];
    presetSummaries[p.name] = lines;
  });

  // Separate effective presets by source.
  const requiredPresets = effectivePresets.filter((p) => p.source === "required");
  const chosenPresets = effectivePresets.filter((p) => p.source !== "required");

  // Separate requirements by workload.
  const agentRequirements = requirements.filter((r) => r.workload === "agent" || !r.workload);
  const buildRequirements = requirements.filter((r) => r.workload === "buildkit");

  // Format a requirement into a readable string.
  function formatRequirement(req) {
    const cap = req.capability || "";
    const target = formatTarget(req.target);
    const ports = formatPorts(req.ports);
    return { what: `${target}${ports ? ` · ${ports}` : ""}`, source: cap };
  }

  function formatTarget(target) {
    if (!target) return "all destinations";
    if (target.kind === "kube-apiserver") return "Kubernetes API server";
    if (target.kind === "selector") {
      const ns = target.namespaceSelector;
      const pod = target.podSelector;
      if (ns && pod) return `${ns} · ${pod}`;
      if (ns) return ns;
      if (pod) return `${pod} in the agent's namespace`;
    }
    if (target.kind === "cidr") return `IP range ${target.cidr}`;
    if (target.kind === "host") return target.host;
    return "unknown";
  }

  function formatPorts(ports) {
    if (!ports?.length) return "";
    return ports.map((p) => `${p.protocol || "TCP"} ${p.port}`).join(", ");
  }

  // Agent namespace.
  const agentNs = network.instance?.spec?.namespace || "";
  const agentNsData = namespaces[agentNs] || {};

  // Sandbox namespace.
  const sandboxNs = agentNs + "-sandbox";
  const sandboxNsData = namespaces[sandboxNs] || {};

  // Build namespace.
  const buildNs = agentNs + "-build";
  const buildNsData = namespaces[buildNs] || {};

  // Format preset rows for a group.
  function presetRows(presetList, showSummary = true) {
    return presetList.map((p) => {
      const summary = showSummary && presetSummaries[p.name]?.[0];
      const invalid = presetIsInvalid(presets?.find((pp) => pp.name === p.name));
      return (
        <RuleRow
          key={p.name}
          what={
            <span>
              <strong>{p.name}</strong>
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

  return (
    <div className="space-y-4">
      {/* Info banner */}
      <div className="flex items-start gap-2.5 rounded-lg border border-sky-500/30 bg-sky-500/10 px-3 py-2.5 text-xs text-sky-300">
        <span className="mt-0.5 shrink-0">
          <svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/></svg>
        </span>
        <div className="min-w-0 flex-1">
          Agent egress is <strong>Restricted</strong> on this AgentHive. This agent can connect only to what's listed here. Changes apply immediately; no restart needed.
        </div>
        {onEdit && (
          <button type="button" onClick={onEdit} className="shrink-0 rounded-md border border-border bg-background px-2.5 py-1 text-xs font-medium hover:bg-muted">
            Edit presets
          </button>
        )}
      </div>

      {/* Agent namespace */}
      <NamespaceBlock title="Agent" namespace={agentNs} subtitle="the agent pod, task Jobs, the clone Job">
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
        <ApplyStatus condition={agentNsData.egressPoliciesApplied || agentNsData.EgressPoliciesApplied} />
      </NamespaceBlock>

      {/* Sandbox namespace */}
      <NamespaceBlock title="Sandbox" namespace={sandboxNs} subtitle="workloads the agent deploys">
        <RuleGroup title="Internal connections">
          <RuleRow what="pods in this namespace" source="same namespace" />
          <RuleRow what="cluster DNS · UDP/TCP 53" source="every agent" />
        </RuleGroup>
        <RuleGroup title="Presets" description="The same as the agent's.">
          {presetRows([...requiredPresets, ...chosenPresets], false)}
        </RuleGroup>
        <ApplyStatus condition={sandboxNsData.egressPoliciesApplied || sandboxNsData.EgressPoliciesApplied} />
      </NamespaceBlock>

      {/* Build namespace (only if agent has buildkit) */}
      {network.instance?.spec?.capabilities?.buildkit != null && (
        <NamespaceBlock title="Build" namespace={buildNs} subtitle="BuildKit: base images and RUN steps">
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
          <ApplyStatus condition={buildNsData.egressPoliciesApplied || buildNsData.EgressPoliciesApplied} />
        </NamespaceBlock>
      )}

      {/* Children list (only if agent has agenthive-access) */}
      {network.instance?.spec?.capabilities?.["agenthive-access"] != null && (
        <div className="rounded-lg border border-border bg-card px-4 py-3 text-xs">
          <div className="mb-2 font-medium text-[12.5px]">Egress presets children may use</div>
          {childrenRows()}
        </div>
      )}
    </div>
  );
}

export function AgentNetworkTab({ instance, onEdit }) {
  const [network, setNetwork] = useState(null);
  const [presets, setPresets] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  useEffect(() => {
    let live = true;
    Promise.all([
      api.getInstanceNetwork(instance.spec.id).catch((err) => { throw err; }),
      api.listEgressPresets().catch(() => []),
    ])
      .then(([net, presets]) => {
        if (live) {
          setNetwork({ ...net, instance });
          setPresets(presets || []);
          setError("");
        }
      })
      .catch((err) => {
        if (live) setError(err.message);
      })
      .finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [instance.spec.id]);

  if (loading) {
    return <p className="py-6 text-sm text-muted-foreground">Loading…</p>;
  }

  if (error && !network) {
    return <p className="py-6 text-sm text-destructive">Failed to load network info: {error}</p>;
  }

  // If the API call failed but we can still show something, degrade gracefully.
  if (!network) {
    return <p className="py-6 text-sm text-muted-foreground">Network details not available yet.</p>;
  }

  if (network.mode === "open") {
    return <OpenMessage onEdit={onEdit} />;
  }

  return <RestrictedContent network={network} presets={presets} onEdit={onEdit} />;
}
