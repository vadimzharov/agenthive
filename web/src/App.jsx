import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Sidebar } from "./components/Sidebar";
import { AgentsPage } from "./components/AgentsPage";
import { AgentTerminalPage } from "./components/AgentTerminalPage";
import { ShellPage } from "./components/ShellPage";
import { TaskOutputPage } from "./components/TaskOutputPage";
import { SettingsPage } from "./components/SettingsPage";
import { CredentialsPage } from "./components/CredentialsPage";
import { SavedConfigsPage } from "./components/SavedConfigsPage";
import { HarnessPage } from "./components/HarnessPage";
import { api } from "./lib/api";

// Instance list lives here, not inside AgentsPage, now that two things
// need it in sync: the sidebar's per-instance nav rows and the Agents
// table -- a create/delete anywhere has to be reflected in both without
// a second, possibly-stale fetch.
export default function App() {
  const [view, setView] = useState({ type: "agents" });
  const [instances, setInstances] = useState([]);
  const [instancesLoading, setInstancesLoading] = useState(true);
  const [instancesError, setInstancesError] = useState("");
  // Optimistic rows for a Create that's still running server-side (~10-
  // 15s against this cluster: namespace + quota + network policies +
  // secrets + Helm install) -- see InstanceDialog.jsx's handleSubmit,
  // which now hands off to handleCreate below instead of awaiting the
  // request itself. AgentHive's own store doesn't record the
  // instance until Create fully succeeds, so the real list has nothing
  // to show for this stretch regardless -- this is purely a client-side
  // placeholder, never sent anywhere, replaced by the real thing (or
  // removed on failure) once the request resolves.
  const [pendingInstances, setPendingInstances] = useState([]);
  const [createError, setCreateError] = useState("");

  const refreshInstances = useCallback(async () => {
    try {
      const list = await api.listInstances();
      setInstances(list || []);
      setInstancesError("");
    } catch (err) {
      setInstancesError(err.message);
    } finally {
      setInstancesLoading(false);
    }
  }, []);

  useEffect(() => {
    refreshInstances();
  }, [refreshInstances]);

  const handleCreate = useCallback(
    (payload) => {
      setCreateError("");
      setPendingInstances((p) => [
        ...p,
        {
          spec: { ...payload, agentType: payload.agentType || "opencode" },
          phase: "Provisioning",
          message: "Submitted -- creating namespace and installing…",
          pending: true,
        },
      ]);
      api
        .createInstance(payload)
        .catch((err) => setCreateError(`Failed to create "${payload.name}": ${err.message}`))
        .finally(() => {
          setPendingInstances((p) => p.filter((inst) => inst.spec.name !== payload.name));
          refreshInstances();
        });
    },
    [refreshInstances]
  );

  // Merged view for both the sidebar's nav list and the Agents table --
  // a pending row drops out the moment its real counterpart shows up in
  // `instances` (Create resolved), so there's never a visible duplicate.
  const displayInstances = useMemo(() => {
    const known = new Set(instances.map((i) => i.spec.name));
    return [...instances, ...pendingInstances.filter((p) => !known.has(p.spec.name))];
  }, [instances, pendingInstances]);

  let page;
  if (view.type === "terminal") {
    const instance = instances.find((i) => i.spec.name === view.name);
    page = (
      <AgentTerminalPage
        instance={instance}
        loading={instancesLoading && !instance}
        onBack={() => setView({ type: "agents" })}
      />
    );
  } else if (view.type === "shell") {
    const instance = instances.find((i) => i.spec.name === view.name);
    page = (
      <ShellPage instance={instance} loading={instancesLoading && !instance} onBack={() => setView({ type: "agents" })} />
    );
  } else if (view.type === "task-output") {
    const instance = instances.find((i) => i.spec.name === view.name);
    page = (
      <TaskOutputPage
        instance={instance}
        loading={instancesLoading && !instance}
        onBack={() => setView({ type: "agents" })}
      />
    );
  } else if (view.type === "settings") {
    page = <SettingsPage />;
  } else if (view.type === "credentials") {
    page = <CredentialsPage />;
  } else if (view.type === "saved-configs") {
    page = <SavedConfigsPage />;
  } else if (view.type === "harness") {
    page = <HarnessPage />;
  } else {
    page = (
      <AgentsPage
        instances={displayInstances}
        loading={instancesLoading}
        error={instancesError}
        onRefresh={refreshInstances}
        onCreate={handleCreate}
        createError={createError}
        onDismissCreateError={() => setCreateError("")}
        onViewTaskOutput={(inst) => setView({ type: "task-output", name: inst.spec.name })}
      />
    );
  }

  // The terminal/shell views want the full viewport (no centered max-width
  // column, no page padding) -- a real terminal panel should fill the
  // space it's given, same reasoning a code editor panel would.
  const isFullBleed = view.type === "terminal" || view.type === "shell";

  return (
    <div className="flex min-h-screen bg-background">
      <Sidebar active={view} onNavigate={setView} instances={instances} />
      <main className="flex-1 overflow-y-auto">
        {isFullBleed ? page : <div className="px-8 py-8">{page}</div>}
      </main>
    </div>
  );
}
