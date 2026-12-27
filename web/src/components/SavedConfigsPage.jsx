import React, { useEffect, useState } from "react";
import { Archive, FolderOpen, Trash2 } from "lucide-react";
import { Card } from "./ui/card";
import { DOCS } from "../lib/docsLinks";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { PageHeader } from "./ui/PageHeader";
import { Button } from "./ui/button";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { api } from "../lib/api";
import { effectiveOwner, ownerLabel } from "../lib/owner";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";

function formatSize(bytes) {
  if (!bytes) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  let i = 0;
  let n = bytes;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

// Saved Claude/Codex config tarballs (login + session history) --
// created via each instance row's own "Save config" action
// (InstanceTable.jsx), restored into a brand-new instance from the
// create-instance dialog's "Restore saved config" field. This page is
// the list/delete half, plus "Access files" (issue #25, ConfigFilesPage.
// jsx) for editing one in a terminal -- see issue #3 for why there's no
// "save from instance" action here: that always starts from a specific
// running instance, not from this page.
export function SavedConfigsPage({ onAccessFiles, user, authMode, onCreateHelper }) {
  // Owners exist only when users do (auth.mode local/proxy); same rule as
  // the Agents and Credentials pages.
  const showOwners = user?.role === "admin" && !!authMode && authMode !== "none";
  const ownerCols = showOwners ? 1 : 0;
  const [configs, setConfigs] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [deleteTarget, setDeleteTarget] = useState(null);

  useEffect(() => {
    refresh();
  }, []);

  async function refresh() {
    try {
      setConfigs((await api.listSavedConfigs()) || []);
      setError("");
    } catch (err) {
      setError(`Failed to load: ${err.message}`);
    } finally {
      setLoading(false);
    }
  }

  function handleDelete(id) {
    setDeleteTarget(id);
  }
  async function confirmDelete() {
    await api.deleteSavedConfig(deleteTarget);
    await refresh();
  }

  return (
    <div>
      <PageHeader title="Saved configs" subtitle={<>Config backups saved from running instances (see their “Save config” button) and restorable into a brand-new instance from the create-instance dialog. For Claude/Codex: login + session history. For opencode: config files only (agents, commands, plugins, themes) -- login and session history are not included. <a href={DOCS.savedConfigs} target="_blank" rel="noopener" className="text-accent hover:underline text-xs">Learn more</a></>} actions={<AskHelperControl isAdmin={authMode === "none" || user?.role === "admin"} onCreateHelper={onCreateHelper} placeID="saved-configs/list" conversationKey="saved-configs-list" values={{ configCount: configs.length, message: error }} />} />

      <Card className="overflow-hidden">
        <Table>
          <Thead>
            <Tr>
              <Th>Name</Th>
              {showOwners && <Th>Owner</Th>}
              <Th>Agent</Th>
              <Th>Saved from</Th>
              <Th>Size</Th>
              <Th>Saved</Th>
              <Th></Th>
            </Tr>
          </Thead>
          <Tbody>
            {error ? (
              <Tr>
                <Td colSpan={6 + ownerCols} className="text-destructive">
                  {error}
                </Td>
              </Tr>
            ) : loading ? (
              <Tr>
                <Td colSpan={6 + ownerCols} className="text-muted-foreground">
                  Loading…
                </Td>
              </Tr>
            ) : configs.length === 0 ? (
              <Tr>
                <Td colSpan={6 + ownerCols} className="text-muted-foreground">
                  No saved configs yet.
                </Td>
              </Tr>
            ) : (
              configs.map((c) => (
                <Tr key={c.id || c.name}>
                  <Td className="font-medium">
                    <span className="inline-flex items-center gap-1.5">
                      <Archive className="h-3.5 w-3.5 text-muted-foreground" />
                      {c.name}
                    </span>
                  </Td>
                  {showOwners && (
                    <Td className="text-muted-foreground text-xs" title={effectiveOwner(c.owner)}>{ownerLabel(c.owner)}</Td>
                  )}
                  <Td className="text-muted-foreground">{c.agentType}</Td>
                  <Td className="text-muted-foreground">{c.sourceInstance}</Td>
                  <Td className="text-muted-foreground">{formatSize(c.sizeBytes)}</Td>
                  <Td className="text-muted-foreground">{c.savedAt ? new Date(c.savedAt).toLocaleString() : "—"}</Td>
                  <Td className="text-right">
                    <div className="inline-flex gap-2">
                      <Button variant="secondary" size="sm" onClick={() => onAccessFiles(c.id)}>
                        <FolderOpen className="h-3.5 w-3.5" /> Access files
                      </Button>
                      <Button variant="danger" size="sm" onClick={() => handleDelete(c.id)}>
                        <Trash2 className="h-3.5 w-3.5" /> Delete
                      </Button>
                    </div>
                  </Td>
                </Tr>
              ))
            )}
          </Tbody>
        </Table>
      </Card>

      <ConfirmDialog
        open={!!deleteTarget}
        onOpenChange={(v) => !v && setDeleteTarget(null)}
        title={`Delete saved config "${deleteTarget}"?`}
        description="This can't be undone."
        onConfirm={confirmDelete}
      />
    </div>
  );
}
