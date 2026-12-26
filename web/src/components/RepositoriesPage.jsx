import React, { useEffect, useState } from "react";
import { GitBranch, Pencil, Plus, Trash2, Users } from "lucide-react";
import { Card } from "./ui/card";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { PageHeader } from "./ui/PageHeader";
import { Button } from "./ui/button";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { Field } from "./ui/label";
import { Input } from "./ui/input";
import { api } from "../lib/api";
import { repoDirName, validateSSHRepoUrl } from "../lib/repos";
import { effectiveOwner, ownerLabel } from "../lib/owner";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";

const EMPTY = { url: "", name: "", defaultRef: "" };

// Fleet-wide list of SSH repositories the New Instance dialog's
// Repository tab can pick from (issue #22). No secrets live here -- the
// SSH key that can actually clone them is a Credentials entry attached
// per instance.
export function RepositoriesPage({ user, authMode, onCreateHelper }) {
  const [repos, setRepos] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  // null = closed; { id?: string, ...fields } = open (id set when editing).
  const [editing, setEditing] = useState(null);
  const [formError, setFormError] = useState("");
  const [saving, setSaving] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState(null);
  const isAdmin = authMode === "none" || user?.role === "admin";
  const showOwners = !!authMode && authMode !== "none" && isAdmin;
  const canManage = (repo) => isAdmin || effectiveOwner(repo.owner) === effectiveOwner(user?.subject);

  useEffect(() => {
    refresh();
  }, []);

  async function refresh() {
    try {
      setRepos((await api.listRepositories()) || []);
      setError("");
    } catch (err) {
      setError(`Failed to load: ${err.message}`);
    } finally {
      setLoading(false);
    }
  }

  function openNew() {
    setFormError("");
    setEditing({ ...EMPTY });
  }

  function openEdit(r) {
    setFormError("");
    setEditing({ id: r.id, url: r.url, name: r.name || "", defaultRef: r.defaultRef || "" });
  }

  async function handleSave(ev) {
    ev.preventDefault();
    const urlErr = validateSSHRepoUrl(editing.url);
    if (urlErr) {
      setFormError(urlErr);
      return;
    }
    const payload = { url: editing.url.trim(), name: editing.name.trim(), defaultRef: editing.defaultRef.trim() };
    setSaving(true);
    try {
      if (editing.id) await api.updateRepository(editing.id, payload);
      else await api.createRepository(payload);
      setEditing(null);
      await refresh();
    } catch (err) {
      setFormError(err.message);
    } finally {
      setSaving(false);
    }
  }

  async function confirmDelete() {
    await api.deleteRepository(deleteTarget.id);
    await refresh();
  }

  async function toggleShared(repo) {
    setError("");
    try {
      await api.setRepositoryShared(repo.id, !repo.shared);
      await refresh();
    } catch (err) {
      setError(err.message);
    }
  }

  const urlError = editing && editing.url.trim() ? validateSSHRepoUrl(editing.url) : "";

  return (
    <div>
      <PageHeader title="Repositories" subtitle={<>
            SSH repositories the New Instance dialog can clone into an agent's workspace. Only SSH URLs are
            accepted -- the key that clones them is an SSH credential (Credentials page) attached to each instance.
          </>} actions={<><Button onClick={openNew}><Plus className="h-4 w-4" /> New repository</Button><AskHelperControl isAdmin={isAdmin} onCreateHelper={onCreateHelper} placeID="repositories/list" conversationKey="repositories-list" values={{ repositoryCount: repos.length, message: error || formError }} /></>} />

      <Card className="overflow-hidden">
        <Table>
          <Thead>
            <Tr>
              <Th>Name</Th>
              <Th>URL</Th>
              <Th>Default branch/tag</Th>
              {showOwners && <Th>Owner</Th>}
              <Th>Access</Th>
              <Th>Used by</Th>
              <Th></Th>
            </Tr>
          </Thead>
          <Tbody>
            {error ? (
              <Tr>
                <Td colSpan={showOwners ? 7 : 6} className="text-destructive">
                  {error}
                </Td>
              </Tr>
            ) : loading ? (
              <Tr>
                <Td colSpan={showOwners ? 7 : 6} className="text-muted-foreground">
                  Loading…
                </Td>
              </Tr>
            ) : repos.length === 0 ? (
              <Tr>
                <Td colSpan={showOwners ? 7 : 6} className="text-muted-foreground">
                  No repositories saved yet.
                </Td>
              </Tr>
            ) : (
              repos.map((r) => (
                <Tr key={r.id}>
                  <Td className="font-medium">
                    <span className="inline-flex items-center gap-1.5">
                      <GitBranch className="h-3.5 w-3.5 text-muted-foreground" />
                      {r.displayName}
                    </span>
                  </Td>
                  <Td className="font-mono text-xs text-muted-foreground break-all">{r.url}</Td>
                  <Td className="text-muted-foreground">{r.defaultRef || "— remote default —"}</Td>
                  {showOwners && <Td className="text-muted-foreground text-xs" title={effectiveOwner(r.owner)}>{ownerLabel(r.owner)}</Td>}
                  <Td>{r.shared ? "Shared" : "Personal"}</Td>
                  <Td className="text-muted-foreground">{r.usedBy?.length ? r.usedBy.join(", ") : "—"}</Td>
                  <Td className="text-right whitespace-nowrap">
                    {isAdmin && authMode !== "none" && (effectiveOwner(r.owner) === "none:" || effectiveOwner(r.owner) === effectiveOwner(user?.subject)) && (
                      <Button variant="secondary" size="sm" className="mr-2" onClick={() => toggleShared(r)}>
                        <Users className="h-3.5 w-3.5" /> {r.shared ? "Unshare" : "Share"}
                      </Button>
                    )}
                    {canManage(r) && (
                      <>
                        <Button variant="secondary" size="sm" className="mr-2" onClick={() => openEdit(r)}>
                          <Pencil className="h-3.5 w-3.5" /> Edit
                        </Button>
                        <Button variant="danger" size="sm" onClick={() => setDeleteTarget(r)}>
                          <Trash2 className="h-3.5 w-3.5" /> Delete
                        </Button>
                      </>
                    )}
                  </Td>
                </Tr>
              ))
            )}
          </Tbody>
        </Table>
      </Card>

      <Dialog open={!!editing} onOpenChange={(v) => !v && setEditing(null)}>
        <DialogContent>
          <DialogHeader title={editing?.id ? "Edit repository" : "New repository"} />
          {editing && (
            <form onSubmit={handleSave}>
              <DialogBody>
                <Field label="SSH URL">
                  <Input
                    required
                    autoFocus
                    placeholder="git@github.com:org/repo.git"
                    value={editing.url}
                    onChange={(e) => setEditing((f) => ({ ...f, url: e.target.value }))}
                  />
                </Field>
                {urlError && <p className="text-xs text-destructive -mt-2 mb-2">{urlError}</p>}
                <Field label="Display name" hint={`(optional; defaults to "${repoDirName(editing.url) || "repo name"}")`}>
                  <Input
                    value={editing.name}
                    onChange={(e) => setEditing((f) => ({ ...f, name: e.target.value }))}
                  />
                </Field>
                <Field label="Default branch/tag" hint="(optional; pre-fills the New Instance dialog)">
                  <Input
                    placeholder="main"
                    value={editing.defaultRef}
                    onChange={(e) => setEditing((f) => ({ ...f, defaultRef: e.target.value }))}
                  />
                </Field>
                {formError && <p className="text-sm text-destructive mb-2">{formError}</p>}
              </DialogBody>
              <DialogFooter>
                <Button type="button" variant="secondary" onClick={() => setEditing(null)}>
                  Cancel
                </Button>
                <Button type="submit" disabled={saving}>
                  {saving ? "Saving…" : "Save"}
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!deleteTarget}
        onOpenChange={(v) => !v && setDeleteTarget(null)}
        title={`Delete repository "${deleteTarget?.displayName}"?`}
        description={
          deleteTarget?.usedBy?.length
            ? `Used by ${deleteTarget.usedBy.join(", ")}. Those agents keep their own copy of the URL and their cloned workspace -- this only removes it from this list and the New Instance picker.`
            : "Removes it from this list only. Instances that already cloned it are unaffected."
        }
        onConfirm={confirmDelete}
      />
    </div>
  );
}
