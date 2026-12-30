import React, { useEffect, useMemo, useState } from "react";
import { BackupRestoreTile } from "./BackupRestore";
import { SettingsShell, settingsGroup } from "./settings/SettingsShell";
import { SettingsGroupContext } from "./settings/SettingCard";
import { createDirtyRegistry, UNSAVED_MESSAGE } from "./settings/dirtyRegistry";
import { AgentDefaultsGroup } from "./settings/AgentDefaultsGroup";
import { StorageGroup } from "./settings/StorageGroup";
import { RoutingGroup } from "./settings/RoutingGroup";
import { PolicyGroup } from "./settings/PolicyGroup";
import { UsersGroup } from "./settings/UsersGroup";
import { StatusGroup } from "./settings/StatusGroup";
import { SandboxPermissionsGroup } from "./settings/SandboxPermissionsGroup";
import { HelperSettingsGroup } from "./settings/HelperSettingsGroup";
import { ChatSettingsGroup } from "./settings/ChatSettingsGroup";

// The Settings page (#1195): one group of setting cards at a time, chosen in
// the sub-navigation (/settings/<group>). Each card saves on its own. While a
// card has unsaved edits, switching group, leaving the page or closing the
// tab asks first.
export function SettingsPage({ authMode, isAdmin = false, group = "defaults", onGroupChange, onNavigate, setLeaveGuard, onCreateHelper, chatStatus }) {
  const [telegramBot, setTelegramBot] = useState("unknown");
  // No redirect: isAdmin is false until the sign-in state has loaded.
  const current = settingsGroup(group === "ask-helper" && !isAdmin ? "defaults" : group).id;
  const registry = useMemo(() => createDirtyRegistry(), []);
  const [dirtyGroups, setDirtyGroups] = useState(() => new Set());
  useEffect(() => registry.subscribe(() => setDirtyGroups(registry.dirtyGroups())), [registry]);

  // /settings alone shows Agent defaults under its own URL.
  useEffect(() => {
    if (window.location.pathname === "/settings" || window.location.pathname === "/settings/") {
      window.history.replaceState(window.history.state, "", `/settings/${current}`);
    }
  }, [current]);

  // App's navigate() and Back/Forward run this before leaving; switching
  // group goes through navigate() too.
  const dirty = dirtyGroups.size > 0;
  useEffect(() => {
    if (!setLeaveGuard) return undefined;
    setLeaveGuard(dirty ? () => () => window.confirm(UNSAVED_MESSAGE) : null);
    return () => setLeaveGuard(null);
  }, [dirty, setLeaveGuard]);
  useEffect(() => {
    if (!dirty) return undefined;
    const onBeforeUnload = (event) => { event.preventDefault(); event.returnValue = ""; };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, [dirty]);

  const context = useMemo(() => ({ group: current, registry }), [current, registry]);
  return <SettingsShell group={current} dirtyGroups={dirtyGroups} onGroupChange={onGroupChange} isAdmin={isAdmin} onCreateHelper={onCreateHelper} chatStatus={chatStatus} telegramBot={telegramBot}>
    <SettingsGroupContext.Provider value={context}>
      {current === "defaults" && <AgentDefaultsGroup />}
      {current === "storage" && <StorageGroup />}
      {current === "routing" && <RoutingGroup onOpenNetwork={onNavigate ? () => onNavigate({ type: "network" }) : undefined} />}
      {current === "policy" && <PolicyGroup authMode={authMode} />}
      {current === "users" && <UsersGroup authMode={authMode} />}
      {current === "sandbox-permissions" && <SandboxPermissionsGroup isAdmin={isAdmin} />}
      {current === "ask-helper" && <HelperSettingsGroup />}
      {current === "chat" && <ChatSettingsGroup chatStatus={chatStatus} onTelegramBotState={setTelegramBot} />}
      {current === "backup" && <BackupRestoreTile isAdmin />}
      {current === "status" && <StatusGroup chatStatus={chatStatus} />}
    </SettingsGroupContext.Provider>
  </SettingsShell>;
}
