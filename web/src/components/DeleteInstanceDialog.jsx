import React, { useEffect, useState } from "react";
import { ConfirmDialog } from "./ui/confirm-dialog.jsx";
import { api } from "../lib/api.js";

// Shared confirmation for Delete from the Agents table and an agent page.
export function DeleteInstanceDialog({ instance, open, onOpenChange, onDeleted, chatStatus }) {
  const [children, setChildren] = useState([]);
  const [teamName, setTeamName] = useState(null);

  useEffect(() => {
    if (!open || !instance || (!instance.spec.capabilities?.["agenthive-access"] && !(instance.childCount > 0))) {
      setChildren([]);
      return;
    }
    let active = true;
    api.listInstances({ parent: instance.spec.id }).then((list) => {
      if (active) setChildren(list || []);
    }).catch(() => {
      if (active) setChildren([]);
    });
    return () => { active = false; };
  }, [instance?.spec?.id, instance?.childCount, instance?.spec?.capabilities?.["agenthive-access"], open]);

  // Check if this agent is in a team (only when Chat is enabled)
  useEffect(() => {
    if (!open || !instance || !chatStatus?.enabled) return;
    let active = true;
    api.listTeams().then((teams) => {
      if (!active) return;
      for (const team of teams) {
        for (const agent of team.agents) {
          if (agent.agentId === instance.spec.id) {
            setTeamName(team.name);
            return;
          }
        }
      }
      setTeamName(null);
    }).catch(() => {
      // Teams API not available (chat off or not implemented yet)
      if (active) setTeamName(null);
    });
    return () => { active = false; };
  }, [instance?.spec?.id, open]);

  if (!instance) return null;
  const protectedChildren = children.filter((child) => child.spec.deletionProtection);
  return <ConfirmDialog
    open={open}
    onOpenChange={onOpenChange}
    title={`Delete "${instance.spec.name}"?`}
    description={
      <>{instance.spec.volumeRetentionPolicy === "retain"
        ? "This deletes the namespace and PVCs. Bound config, data, workspace, and editor PVs are marked Retain and may be recovered; BuildKit and registry PVs are not included and follow their own reclaim policies."
        : "This deletes the namespace and PVCs but leaves PV reclaim policies unchanged. Backing storage may survive or be removed according to those policies, so deletion may be irreversible."}{teamName && <span className="mt-2 block">This agent is in the <strong>{teamName}</strong> team. Its conversations with the other agents are closed when it is deleted.</span>}{children.length > 0 && <span className="mt-2 block">Also deletes {children.length} children: {children.map((child) => child.spec.name).join(", ")}. {protectedChildren.length > 0 && <strong>Protected children: {protectedChildren.map((child) => child.spec.name).join(", ")}; turn off deletion protection on these first.</strong>}</span>}</>
    }
    confirmDisabled={instance.spec.deletionProtection || protectedChildren.length > 0}
    onConfirm={async () => {
      if (instance.spec.deletionProtection) throw new Error("Deletion protection is on; turn it off first.");
      await api.deleteInstance(instance.spec.id);
      await onDeleted?.(instance);
    }}
  />;
}
