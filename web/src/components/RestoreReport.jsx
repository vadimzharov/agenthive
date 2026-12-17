import React from "react";
import { AlertTriangle, Check, Copy, Loader2 } from "lucide-react";
import { Button } from "./ui/button";
import { api } from "../lib/api";

// Kind label for the restore counts table.
function kindLabel(kind) {
  const labels = {
    "AgentInstance": "Agents",
    "AgentDefinition": "Definitions",
    "AgentTemplate": "Templates",
    "AgentCapability": "Capabilities",
    "EgressPreset": "Egress presets",
    "AgentWebhook": "Webhooks",
    "ConfigMap": "ConfigMaps",
    "Secret": "Secrets",
  };
  return labels[kind] || kind;
}

// Group kinds into rows for the report table.
const GROUP_SETTINGS = ["AgentDefinition", "AgentTemplate", "AgentCapability", "EgressPreset", "ConfigMap"];
const GROUP_CREDENTIALS = ["Secret"];

function groupCounts(counts) {
  if (!counts) return [];
  const rows = [];
  let settingsCount = 0;
  let settingsSkipped = 0;
  let settingsFailed = 0;
  for (const kind of GROUP_SETTINGS) {
    const results = counts[kind];
    if (!results) continue;
    settingsCount += (results.created || 0) + (results.replaced || 0) + (results.unchanged || 0);
    settingsSkipped += results.skipped || 0;
    settingsFailed += results.failed || 0;
  }
  if (settingsCount || settingsSkipped || settingsFailed) {
    rows.push({ label: "Settings, definitions, templates, presets, skills", restored: settingsCount, skipped: settingsSkipped, failed: settingsFailed });
  }

  let credCount = 0;
  let credSkipped = 0;
  let credFailed = 0;
  for (const kind of GROUP_CREDENTIALS) {
    const results = counts[kind];
    if (!results) continue;
    credCount += (results.created || 0) + (results.replaced || 0) + (results.unchanged || 0);
    credSkipped += results.skipped || 0;
    credFailed += results.failed || 0;
  }
  if (credCount || credSkipped || credFailed) {
    rows.push({ label: "Credentials", restored: credCount, skipped: credSkipped, failed: credFailed });
  }

  // Users and API keys (Secrets with agenthive-key- prefix)
  const agentKeySecrets = counts["Secret"];
  if (agentKeySecrets) {
    const keyCount = (agentKeySecrets.created || 0) + (agentKeySecrets.replaced || 0) + (agentKeySecrets.unchanged || 0);
    const keySkipped = agentKeySecrets.skipped || 0;
    const keyFailed = agentKeySecrets.failed || 0;
    if (keyCount || keySkipped || keyFailed) {
      rows.push({ label: "Users and API keys", restored: keyCount, skipped: keySkipped, failed: keyFailed });
    }
  }

  // Webhooks
  const wh = counts["AgentWebhook"];
  if (wh) {
    const wCount = (wh.created || 0) + (wh.replaced || 0) + (wh.unchanged || 0);
    const wSkipped = wh.skipped || 0;
    const wFailed = wh.failed || 0;
    if (wCount || wSkipped || wFailed) {
      rows.push({ label: "Webhooks", restored: wCount, skipped: wSkipped, failed: wFailed });
    }
  }

  // Agents
  const agents = counts["AgentInstance"];
  if (agents) {
    const aCount = (agents.created || 0) + (agents.replaced || 0) + (agents.unchanged || 0);
    const aSkipped = agents.skipped || 0;
    const aFailed = agents.failed || 0;
    if (aCount || aSkipped || aFailed) {
      rows.push({ label: "Agents", restored: aCount, skipped: aSkipped, failed: aFailed });
    }
  }

  return rows;
}

function restoreCountsWritten(counts) {
  if (!counts) return 0;
  let n = 0;
  for (const results of Object.values(counts)) {
    n += (results.created || 0) + (results.replaced || 0) + (results.unchanged || 0);
  }
  return n;
}

function restoreCountsTotal(counts) {
  if (!counts) return 0;
  let n = 0;
  for (const results of Object.values(counts)) {
    for (const v of Object.values(results)) n += v;
  }
  return n;
}

// Format the report as plain text for copying.
function formatReportText(state) {
  if (!state) return "";
  const lines = [];
  lines.push(`Restore ${state.phase === "done" ? "finished" : "incomplete"}`);
  lines.push(`${restoreCountsWritten(state.counts)} of ${restoreCountsTotal(state.counts)} objects written`);
  if (state.entries?.length) {
    const failed = state.entries.filter((e) => e.result === "failed");
    const skipped = state.entries.filter((e) => e.result === "skipped");
    if (failed.length) {
      lines.push("");
      lines.push("Failed:");
      for (const e of failed) {
        lines.push(`  ${e.kind} ${e.name}: ${e.reason || "unknown"}`);
      }
    }
    if (skipped.length) {
      lines.push("");
      lines.push("Skipped:");
      for (const e of skipped) {
        lines.push(`  ${e.kind} ${e.name}: ${e.reason || "unknown"}`);
      }
    }
  }
  return lines.join("\n");
}

export function RestoreReport({ report, onDismiss }) {
  const state = report;
  if (!state) return null;

  const entries = state.entries || [];
  const failed = entries.filter((e) => e.result === "failed");
  const skipped = entries.filter((e) => e.result === "skipped");
  const counts = groupCounts(state.counts);

  const isDone = state.phase === "done";

  return (
    <div className="mt-4 rounded-lg border border-border p-4 space-y-3">
      <h4 className="flex items-center gap-2 text-sm font-semibold">
        {isDone
          ? <Check className="h-4 w-4 text-emerald-400" />
          : <AlertTriangle className="h-4 w-4 text-red-400" />}
        {isDone ? "Restore finished" : "The restore is incomplete"}
      </h4>

      {/* Counts table */}
      {counts.length > 0 && (
        <div className="rounded-md border border-border overflow-hidden text-xs">
          <table className="w-full">
            <thead>
              <tr className="text-muted-foreground font-mono text-[10px] uppercase">
                <th className="text-left p-2">Kind</th>
                <th className="text-right p-2">Restored</th>
                <th className="text-right p-2">Skipped</th>
                <th className="text-right p-2">Failed</th>
              </tr>
            </thead>
            <tbody>
              {counts.map((row, i) => (
                <tr key={i} className="border-t border-border">
                  <td className="p-2">{row.label}</td>
                  <td className="p-2 text-right">{row.restored}</td>
                  <td className="p-2 text-right">{row.skipped || ""}</td>
                  <td className="p-2 text-right">{row.failed || ""}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {/* Needs attention */}
      {skipped.length > 0 && (
        <div>
          <div className="font-mono text-xs uppercase tracking-wider text-muted-foreground mb-2">Needs attention</div>
          <ul className="text-xs text-muted-foreground space-y-1 list-disc pl-4">
            {skipped.map((e, i) => (
              <li key={i}>
                <b>{e.name}</b> is on hold: {e.reason}.{" "}
                <a className="text-accent hover:underline" href={`/agents/${e.name}`}>Open</a>
              </li>
            ))}
          </ul>
        </div>
      )}

      {/* Failed entries */}
      {failed.length > 0 && (
        <div className="rounded-md border border-border overflow-hidden text-xs">
          <table className="w-full">
            <thead>
              <tr className="text-muted-foreground font-mono text-[10px] uppercase">
                <th className="text-left p-2">Object</th>
                <th className="text-left p-2">Reason</th>
              </tr>
            </thead>
            <tbody>
              {failed.map((e, i) => (
                <tr key={i} className="border-t border-border">
                  <td className="p-2 font-semibold">{e.kind} <b>{e.name}</b></td>
                  <td className="p-2 text-muted-foreground">{e.reason}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {state.phase === "incomplete" && (
        <p className="text-xs text-muted-foreground">
          {restoreCountsWritten(state.counts)} of {restoreCountsTotal(state.counts)} objects were written; {failed.length} failed.
          Fix the cause, then finish with the same file. Objects already written are skipped.
        </p>
      )}

      <div className="flex gap-2">
        <Button size="sm" variant="secondary" onClick={() => {
          navigator.clipboard?.writeText(formatReportText(state));
        }}>
          <Copy className="h-3.5 w-3.5" /> Copy report
        </Button>
        <Button size="sm" onClick={() => {
          api.deleteRestoreCurrent().then(() => onDismiss());
        }}>
          Dismiss report
        </Button>
      </div>
    </div>
  );
}

export { groupCounts, restoreCountsWritten, restoreCountsTotal, formatReportText };
