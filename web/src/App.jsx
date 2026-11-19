import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Sidebar } from "./components/Sidebar";
import { AgentsPage } from "./components/AgentsPage";
import { AgentPage } from "./components/AgentPage";
import { TaskOutputPage } from "./components/TaskOutputPage";
import { SettingsPage } from "./components/SettingsPage";
import { CredentialsPage } from "./components/CredentialsPage";
import { SavedConfigsPage } from "./components/SavedConfigsPage";
import { ConfigFilesPage } from "./components/ConfigFilesPage";
import { RepositoriesPage } from "./components/RepositoriesPage";
import { HarnessPage } from "./components/HarnessPage";
import { api } from "./lib/api";
import { useInstancesPoll } from "./hooks/useInstancesPoll";

// Instance list lives here, not inside AgentsPage, now that two things
// need it in sync: the sidebar's per-instance nav rows and the Agents
// table -- a create/delete anywhere has to be reflected in both without
// a second, possibly-stale fetch.
export default function App() {
  const [view, setView] = useState({ type: "agents" });
  const [instances, setInstances] = useState([]);
  const [instancesLoading, setInstancesLoading] = useState(true);
  const [instancesError, setInstancesError] = useState("");
  const [createError, setCreateError] = useState("");
  // Set by a page with something to lose on leaving (ConfigFilesPage's
  // open "Access files" session): returns false to cancel navigation.
  const [leaveGuard, setLeaveGuard] = useState(null);

  const navigate = useCallback(
    (next, { force = false } = {}) => {
      if (!force && leaveGuard && !leaveGuard()) return;
      setView(next);
    },
    [leaveGuard]
  );

  // Busy = any instance mid-change (not taskStatus "Running" — tasks
  // run for 30-60+ minutes; the 5 s idle poll catches completion).
  const getBusy = useCallback(
    (insts) =>
      insts.some(
        (i) =>
          ["Provisioning", "Updating", "Deleting"].includes(i.phase) ||
          (i.steps || []).some((s) => s.state === "Running") ||
          !!i.restarting
      ),
    []
  );

  // Unified background poll: 5 s idle, 2 s busy. Replaces the old busy
  // loop (App.jsx) and the AgentsPage restart interval. Exposes `refresh`
  // for manual calls (create, delete, save, SSE done, etc.) which
  // coalesce with the automatic poll via an in-flight guard and trailing
  // refresh. Pauses when the tab is hidden.
  const [initialLoadDone, setInitialLoadDone] = useState(false);
  const refreshInstances = useInstancesPoll(
    setInstances,
    setInstancesError,
    setInstancesLoading,
    getBusy,
    initialLoadDone
  );

  // Mark initial load as done after the first refresh completes.
  // We track this so the poll knows whether to surface errors (only for
  // the initial load) or keep the last good list silently (background).
  useEffect(() => {
    if (!instancesLoading && !initialLoadDone) {
      setInitialLoadDone(true);
    }
  }, [instancesLoading, initialLoadDone]);

  // The dialog closes once the fast pre-flight passes (InstanceDialog's
  // handleSubmit); Create then returns 202 as soon as the record is
  // written (issue #147), so the real instance is listed right away as
  // Provisioning -- no placeholder row. Its failure, if any, shows up as
  // the instance going Failed and in this banner.
  const handleCreate = useCallback(
    (payload) => {
      setCreateError("");
      api
        .createInstance(payload)
        .then((accepted) => {
          refreshInstances();
          return api.waitForRequest(payload.name, accepted.requestId);
        })
        .catch((err) => setCreateError(`Failed to create "${payload.name}": ${err.message}`))
        .finally(refreshInstances);
    },
    [refreshInstances]
  );

  let page;
  if (view.type === "agent") {
    const instance = instances.find((i) => i.spec.name === view.name);
    page = (
      <AgentPage
        instance={instance}
        loading={instancesLoading && !instance}
        tab={view.tab}
        onTabChange={(tab) => setView({ type: "agent", name: view.name, tab })}
        onBack={() => navigate({ type: "agents" })}
      />
    );
  } else if (view.type === "task-output") {
    const instance = instances.find((i) => i.spec.name === view.name);
    page = (
      <TaskOutputPage
        instance={instance}
        loading={instancesLoading && !instance}
        onBack={() => navigate({ type: "agents" })}
        onRefresh={refreshInstances}
      />
    );
  } else if (view.type === "settings") {
    page = <SettingsPage />;
  } else if (view.type === "credentials") {
    page = <CredentialsPage />;
  } else if (view.type === "repositories") {
    page = <RepositoriesPage />;
  } else if (view.type === "saved-configs") {
    page = <SavedConfigsPage onAccessFiles={(name) => navigate({ type: "saved-config-files", name })} />;
  } else if (view.type === "saved-config-files") {
    page = (
      <ConfigFilesPage
        key={view.name}
        name={view.name}
        onBack={(opts) => navigate({ type: "saved-configs" }, opts)}
        setLeaveGuard={setLeaveGuard}
      />
    );
  } else if (view.type === "harness") {
    page = <HarnessPage />;
  } else {
    page = (
      <AgentsPage
        instances={instances}
        loading={instancesLoading}
        error={instancesError}
        onRefresh={refreshInstances}
        onCreate={handleCreate}
        createError={createError}
        onDismissCreateError={() => setCreateError("")}
        onViewTaskOutput={(inst) => navigate({ type: "task-output", name: inst.spec.name })}
      />
    );
  }

  // The agent page (TTY/Shell tabs) wants the full viewport (no centered
  // max-width column, no page padding) -- a real terminal panel should
  // fill the space it's given, same reasoning a code editor panel would.
  const isFullBleed = view.type === "agent" || view.type === "saved-config-files";

  return (
    <div className="flex min-h-screen bg-background">
      <Sidebar
        active={view.type === "saved-config-files" ? { type: "saved-configs" } : view}
        onNavigate={navigate}
        instances={instances}
      />
      <main className="flex-1 overflow-y-auto">
        {isFullBleed ? page : <div className="px-8 py-8">{page}</div>}
      </main>
    </div>
  );
}
