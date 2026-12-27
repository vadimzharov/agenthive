import React, { useEffect, useState } from "react";
import { KeyRound, Plus, Container, Trash2, Users, Pencil } from "lucide-react";
import { Card } from "./ui/card";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { PageHeader } from "./ui/PageHeader";
import { Input, Textarea } from "./ui/input";
import { Field } from "./ui/label";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { api } from "../lib/api";
import { DOCS } from "../lib/docsLinks";
import { effectiveOwner, ownerLabel } from "../lib/owner";
import { insertPastedRows, parseEnvPaste, serializeEnvRows, validateEnvRows, formatEnvLines, firstMultiLineKey } from "../lib/credentialEnv";
import { credentialNeedsValueBanner } from "../lib/credentialNeeds";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";
import {
  filterCredentialsByAccessAndKind,
  readCredentialKindFilter,
  readCredentialFilter,
  writeCredentialKindFilter,
  writeCredentialFilter,
} from "../lib/credentialsFilter";

const EMPTY_SSH_FORM = { name: "", description: "", sshPrivateKey: "", sshPublicKey: "", sshKnownHosts: "" };
const EMPTY_ENV_FORM = { name: "", description: "", envValuesRaw: "" };
const EMPTY_REGISTRY_FORM = { name: "", description: "", registryServer: "", registryUsername: "", registryPassword: "" };
const EMPTY_FILE_FORM = { name: "", fileName: "", contentBase64: "", description: "", envVar: "" };

const CREDENTIAL_KIND_FILTERS = [["all", "All"], ["ssh", "SSH"], ["env", "Env"], ["file", "File"], ["registry", "Registry"]];

export function CredentialsPage({ user, authMode, onNavigate, onCreateHelper }) {
  const [creds, setCreds] = useState([]);
  const [error, setErrorValue] = useState("");
  const [notice, setNotice] = useState("");
  const [activeForm, setActiveForm] = useState(null); // null | "ssh" | "env" | "registry"
  const [helperPanelOpen, setHelperPanelOpen] = useState(false);
  const [helperSession, setHelperSession] = useState(0);
  const [formErrorKind, setFormErrorKind] = useState("");
  const setError = (message, kind = "") => { setErrorValue(message); setFormErrorKind(kind); };
  const [sshForm, setSshForm] = useState(EMPTY_SSH_FORM);
  const [envForm, setEnvForm] = useState(EMPTY_ENV_FORM);
  const [envMode, setEnvMode] = useState("fields"); // "fields" | "bulk"
  const [registryForm, setRegistryForm] = useState(EMPTY_REGISTRY_FORM);
  const [fileForm, setFileForm] = useState(EMPTY_FILE_FORM);
  const [deleteTarget, setDeleteTarget] = useState(null);
  const [shareTarget, setShareTarget] = useState(null);
  const [editTarget, setEditTarget] = useState(null);
  const [showTyped, setShowTyped] = useState(false);
  useEffect(() => { setHelperPanelOpen(false); setHelperSession((session) => session + 1); }, [activeForm]);
  const closeHelperOnEscape = (event) => { if (helperPanelOpen) { event.preventDefault(); setHelperPanelOpen(false); } };
  const helperDialogClass = helperPanelOpen ? "h-[88vh] max-w-[min(1050px,96vw)] overflow-hidden" : "";
  const helperFormClass = helperPanelOpen ? "max-h-[calc(88vh-4.5rem)] overflow-y-auto lg:mr-[380px]" : "";
  const [accessFilter, setAccessFilter] = useState(() =>
    readCredentialFilter(user?.subject),
  );
  const [kindFilter, setKindFilter] = useState(() => readCredentialKindFilter(user?.subject));
  const isAdmin = authMode === "none" || user?.role === "admin";
  const showOwners = !!authMode && authMode !== "none" && isAdmin;
  const canManage = (credential) => isAdmin || effectiveOwner(credential.owner) === effectiveOwner(user?.subject);

  useEffect(() => {
    refresh();
  }, []);

  async function refresh() {
    try {
      setCreds(await api.listCredentials());
    } catch (err) {
      setError(`Failed to load: ${err.message}`);
    }
  }

  function openSSH() {
    setEditTarget(null);
    setShowTyped(false);
    setError("");
    setSshForm(EMPTY_SSH_FORM);
    setActiveForm("ssh");
  }

  function openEnv() {
    setEditTarget(null);
    setShowTyped(false);
    setError("");
    setEnvForm({ name: "", description: "", rows: [] });
    setEnvMode("fields");
    setActiveForm("env");
  }

  function openRegistry() {
    setEditTarget(null);
    setShowTyped(false);
    setError("");
    setRegistryForm(EMPTY_REGISTRY_FORM);
    setActiveForm("registry");
  }

  function editCredential(c) {
    setError(""); setEditTarget(c); setShowTyped(false);
    if (c.kind === "ssh") {
      setSshForm({ name: c.name, description: c.description || "", sshPrivateKey: "", sshPublicKey: "", sshKnownHosts: "" }); setActiveForm("ssh");
    } else if (c.kind === "env") {
      setEnvForm({ name: c.name, description: c.description || "", rows: (c.envKeys || []).map((key) => ({ key, value: "", unchanged: true })) }); setEnvMode("fields"); setActiveForm("env");
    } else if (c.kind === "file") {
      setFileForm({ name: c.name, fileName: c.fileName, contentBase64: "", description: c.description || "", envVar: c.envVar || "" }); setActiveForm("file");
    } else {
      setRegistryForm({ name: c.name, description: c.description || "", registryServer: c.registryServer, registryUsername: "", registryPassword: "" }); setActiveForm("registry");
    }
  }

  async function submitSSH(ev) {
    ev.preventDefault();
    if (editTarget) return submitUpdate({ name: sshForm.name, kind: "ssh", description: sshForm.description, ...(sshForm.sshPrivateKey ? { sshPrivateKey: sshForm.sshPrivateKey } : {}), ...(sshForm.sshPublicKey ? { sshPublicKey: sshForm.sshPublicKey } : {}), ...(sshForm.sshKnownHosts ? { sshKnownHosts: sshForm.sshKnownHosts } : {}) });
    await submit({ name: sshForm.name, kind: "ssh", ...sshForm });
  }

  async function submitEnv(ev) {
    ev.preventDefault();
    let rows = envForm.rows || [];
    // In bulk mode, parse the text into rows first
    if (envMode === "bulk" && !editTarget) {
      try { rows = parseEnvPaste(envForm.bulkText || ""); } catch (err) { setError(err.message, "environment-line"); return; }
    }
    if (editTarget) {
      const validation = validateEnvRows(rows); if (validation) { setError(validation, "environment-line"); return; }
      return submitUpdate({ name: envForm.name, kind: "env", description: envForm.description, envValues: serializeEnvRows(rows) });
    }
    const validation = validateEnvRows(rows); if (validation) { setError(validation, "environment-line"); return; }
    await submit({ name: envForm.name, kind: "env", description: envForm.description, envValues: Object.fromEntries(rows.map(({key,value}) => [key,value])) });
  }

  async function submitFile(ev) {
    ev.preventDefault();
    const payload = { name: fileForm.name, kind: "file", fileName: fileForm.fileName, description: fileForm.description, envVar: fileForm.envVar, ...(fileForm.contentBase64 ? { contentBase64: fileForm.contentBase64 } : {}) };
    if (editTarget) return submitUpdate(payload);
    if (!fileForm.contentBase64) { setError("Choose a file or paste its contents."); return; }
    await submit(payload);
  }

  async function submitRegistry(ev) {
    ev.preventDefault();
    if (editTarget) {
      if (!!registryForm.registryUsername !== !!registryForm.registryPassword) { setError("Enter both username and password to replace registry credentials."); return; }
      return submitUpdate({ name: registryForm.name, kind: "registry", description: registryForm.description, registryServer: registryForm.registryServer, ...(registryForm.registryUsername ? { registryUsername: registryForm.registryUsername, registryPassword: registryForm.registryPassword } : {}) });
    }
    await submit({ name: registryForm.name, kind: "registry", ...registryForm });
  }

  async function submitUpdate(payload) {
    setError(""); setNotice("");
    try { await api.updateCredential(editTarget.id, payload); setActiveForm(null); setEditTarget(null); await refresh(); setNotice("Saved. Agents using this credential show an update; apply it to pick up the change."); }
    catch (err) { setError(err.message); }
  }

  async function submit(payload) {
    setError("");
    try {
      await api.createCredential(payload);
      setActiveForm(null);
      setEditTarget(null);
      setSshForm(EMPTY_SSH_FORM);
      setEnvForm(EMPTY_ENV_FORM);
      setRegistryForm(EMPTY_REGISTRY_FORM);
      setFileForm(EMPTY_FILE_FORM);
      await refresh();
    } catch (err) {
      setError(err.message);
    }
  }

  function handleDelete(credential) {
    setDeleteTarget(credential);
  }
  async function confirmDelete() {
    await api.deleteCredential(deleteTarget.id);
    await refresh();
  }
  async function toggleShared(credential) {
    if (!credential.shared) {
      setShareTarget(credential);
      return;
    }
    setError("");
    try {
      await api.setCredentialShared(credential.id, false);
      await refresh();
    } catch (err) {
      setError(err.message);
    }
  }
  async function confirmShare() {
    await api.setCredentialShared(shareTarget.id, true);
    await refresh();
  }

  const filteredCreds = filterCredentialsByAccessAndKind(creds, accessFilter, kindFilter);
  const needsValueCount = creds.filter((credential) => credential.needsValue && canManage(credential)).length;

  function setAccessFilterValue(value) {
    setAccessFilter(value);
    writeCredentialFilter(user?.subject, value);
  }

  function setKindFilterValue(value) {
    setKindFilter(value);
    writeCredentialKindFilter(user?.subject, value);
  }

  return (
    <div>
      <PageHeader title="Credentials" subtitle={<>
            Saved once, attached to any number of instances from the instance form's SSH/env fields.
            Values are never shown again after creation -- only the name and (for env bundles) which keys
            it sets.{" "}
            <a href={DOCS.credentials} target="_blank" rel="noopener" className="text-accent hover:underline text-xs">Learn more</a>
          </>} actions={<div className="flex flex-wrap gap-2">
          <Button onClick={openSSH}>
            <KeyRound className="h-4 w-4" /> New SSH key
          </Button>
          <Button onClick={openEnv}>
            <Plus className="h-4 w-4" /> New env bundle
          </Button>
          <Button onClick={() => { setEditTarget(null); setFileForm(EMPTY_FILE_FORM); setActiveForm("file"); }}><Plus className="h-4 w-4" /> New file credential</Button>
          <Button onClick={openRegistry}>
            <Container className="h-4 w-4" /> New registry credential
          </Button>
          <AskHelperControl isAdmin={isAdmin} onCreateHelper={onCreateHelper} placeID="credentials/list" conversationKey="credentials-list" values={{ entryCount: creds.length, message: error }} />
        </div>
      } />

      <div className="flex flex-wrap items-center gap-x-5 gap-y-2 mb-3">
        <div className="flex items-center gap-2">
          <label className="text-sm text-muted-foreground">Access</label>
          <div className="flex rounded-md border border-border overflow-hidden" role="radiogroup" aria-label="Filter credentials by access">
            {["all", "shared", "personal"].map((value) => (
              <button
                key={value}
                type="button"
                role="radio"
                aria-checked={accessFilter === value}
                onClick={() => setAccessFilterValue(value)}
                className={
                  "px-3 py-1 text-sm font-medium cursor-pointer " +
                  (accessFilter === value
                    ? "bg-accent text-accent-foreground"
                    : "text-muted-foreground hover:bg-muted")
                }
              >
                {value.charAt(0).toUpperCase() + value.slice(1)}
              </button>
            ))}
          </div>
        </div>
        <div className="flex items-center gap-2">
          <label className="text-sm text-muted-foreground">Kind</label>
          <div className="flex rounded-md border border-border overflow-hidden" role="radiogroup" aria-label="Filter credentials by kind">
            {CREDENTIAL_KIND_FILTERS.map(([value, label]) => (
              <button
                key={value}
                type="button"
                role="radio"
                aria-checked={kindFilter === value}
                onClick={() => setKindFilterValue(value)}
                className={
                  "px-3 py-1 text-sm font-medium cursor-pointer " +
                  (kindFilter === value
                    ? "bg-accent text-accent-foreground"
                    : "text-muted-foreground hover:bg-muted")
                }
              >
                {label}
              </button>
            ))}
          </div>
        </div>
      </div>

      <Card className="overflow-hidden">
        <Table>
          <Thead>
            <Tr>
              <Th>Name</Th>
              <Th>Kind</Th>
              <Th>Details</Th>
              {showOwners && <Th>Owner</Th>}
              <Th>Access</Th>
              <Th>Used by</Th>{isAdmin && <Th>Used by settings</Th>}
              <Th></Th>
            </Tr>
          </Thead>
          <Tbody>
            {creds.length === 0 ? (
              <Tr>
                <Td colSpan={(showOwners ? 7 : 6) + (isAdmin ? 1 : 0)} className="text-muted-foreground">
                  No credentials saved yet.
                </Td>
              </Tr>
            ) : filteredCreds.length === 0 ? (
              <Tr>
                <Td colSpan={(showOwners ? 7 : 6) + (isAdmin ? 1 : 0)} className="text-muted-foreground">
                  No credentials match these filters.
                </Td>
              </Tr>
            ) : (
              filteredCreds.map((c) => (
                <Tr key={c.id}>
                  <Td className="font-medium">{c.name}</Td>
                  <Td>{c.kind}</Td>
                  <Td className="text-muted-foreground">
                    {c.kind === "env"
                      ? <>{(c.envKeys || []).join(", ")}{c.reservedKeys?.length > 0 && <p className="mt-1 text-xs text-amber-400">{c.reservedKeys.map((key) => <span className="block" key={key}><code>{key}</code> is set by AgentHive and is ignored or overrides the agent; remove it.</span>)}</p>}</>
                      : c.kind === "registry"
                      ? c.registryServer
                      : c.kind === "file"
                      ? <>{c.fileName} · {c.size} bytes{c.envVar ? ` · ${c.envVar}` : ""}</>
                      : "deploy keypair"}
                    {c.description && <p className="mt-1 max-w-xs truncate text-xs text-muted-foreground" title={c.description}>{c.description}</p>}
                  </Td>
                  {showOwners && <Td className="text-muted-foreground text-xs" title={effectiveOwner(c.owner)}>{ownerLabel(c.owner)}</Td>}
                  <Td>{c.shared ? "Shared" : "Personal"}</Td>
                  <Td className="text-muted-foreground">
                    {(c.usedBy?.length || c.usedByTemplates?.length) ? <span title={[...(c.usedBy || []).map((name) => `agent ${name}`), ...(c.usedByTemplates || []).map((name) => `template ${name}`)].join(", ")}>{[...(c.usedBy || []), ...(c.usedByTemplates || []).map((name) => `template ${name}`)].join(", ")}</span> : "—"}
                  </Td>
                  {isAdmin && <Td className="text-muted-foreground">{c.usedBySettings?.length ? c.usedBySettings.join(", ") : "—"}</Td>}
                  <Td className="text-right whitespace-nowrap">
                    {/* In use: the API refuses the delete (409), so say why up front. */}
                    {c.needsValue && <span className="mr-2 rounded-full border border-amber-500/40 bg-amber-500/10 px-2 py-1 text-xs font-medium text-amber-300">Needs a value</span>}
                    <span title={[...(c.usedBy || []).map((name) => `agent ${name}`), ...(c.usedByTemplates || []).map((name) => `template ${name}`), ...(isAdmin ? c.usedBySettings || [] : [])].length ? `Used by ${[...(c.usedBy || []).map((name) => `agent ${name}`), ...(c.usedByTemplates || []).map((name) => `template ${name}`), ...(isAdmin ? c.usedBySettings || [] : [])].join(", ")}` : undefined}>
                      {isAdmin && authMode !== "none" && (effectiveOwner(c.owner) === "none:" || effectiveOwner(c.owner) === effectiveOwner(user?.subject)) && (
                        <Button variant="secondary" size="sm" className="mr-2" onClick={() => toggleShared(c)}>
                          <Users className="h-3.5 w-3.5" /> {c.shared ? "Unshare" : "Share"}
                        </Button>
                      )}
                      {canManage(c) && <Button variant={c.needsValue ? "default" : "secondary"} size="sm" className="mr-2" onClick={() => editCredential(c)}><Pencil className="h-3.5 w-3.5" /> {c.needsValue ? "Enter value…" : "Edit"}</Button>}
                      {canManage(c) && <Button
                        variant="danger"
                        size="sm"
                        disabled={c.usedBy?.length > 0}
                        onClick={() => handleDelete(c)}
                      >
                        <Trash2 className="h-3.5 w-3.5" /> Delete
                      </Button>}
                    </span>
                  </Td>
                </Tr>
              ))
            )}
          </Tbody>
        </Table>
      </Card>

      <Dialog open={activeForm === "ssh"} onOpenChange={(v) => !v && setActiveForm(null)}>
        <DialogContent className={helperDialogClass} onEscapeKeyDown={closeHelperOnEscape}>
          <DialogHeader title={editTarget ? `Edit SSH key: ${editTarget.name}` : "New SSH key"} actions={<AskHelperControl insideDialog panelOpen={helperPanelOpen} onPanelOpenChange={setHelperPanelOpen} isAdmin={authMode === "none" || user?.role === "admin"} onCreateHelper={onCreateHelper} placeID="credentials/form" conversationKey={`credentials-${helperSession}`} values={{ kind: "SSH", operation: editTarget ? "edit" : "new", message: error }} />} />
          <form className={helperFormClass} onSubmit={submitSSH}>
            <DialogBody>
              <Field label="Name">
                <Input
                  required
                  pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?"
                  maxLength={63}
                  readOnly={!!editTarget}
                  placeholder="github-deploy-key"
                  value={sshForm.name}
                  onChange={(e) => setSshForm((f) => ({ ...f, name: e.target.value }))}
                />
              </Field>
              <Field label="Description" hint="Optional. Help agents and people recognize when to use this credential."><Input maxLength={500} placeholder="GitHub token for worker agents: push branches, open PRs" value={sshForm.description} onChange={(e) => setSshForm((f) => ({ ...f, description: e.target.value }))} /></Field>
              <p className="text-xs text-muted-foreground mb-2">
                A dedicated deploy keypair for opencode's own git clone/push -- not your real ~/.ssh.
              </p>
              <Field label="Private key" hint={editTarget ? "Stored value hidden. Enter a replacement or leave blank to keep it." : undefined}>
                <Textarea
                  required={!editTarget}
                  rows={4}
                  placeholder={editTarget ? "•••••••• (stored value hidden)" : "-----BEGIN OPENSSH PRIVATE KEY-----"}
                  spellCheck={false}
                  autoComplete="off"
                  className="font-mono"
                  value={sshForm.sshPrivateKey}
                  onChange={(e) => setSshForm((f) => ({ ...f, sshPrivateKey: e.target.value }))}
                />
              </Field>
              <Field label="Public key" hint={editTarget ? "Stored value hidden. Leave blank to keep it." : undefined}>
                <Textarea
                  rows={2} placeholder={editTarget ? "•••••••• (stored value hidden)" : "ssh-ed25519 ..."}
                  spellCheck={false}
                  autoComplete="off"
                  className="font-mono"
                  value={sshForm.sshPublicKey}
                  onChange={(e) => setSshForm((f) => ({ ...f, sshPublicKey: e.target.value }))}
                />
              </Field>
              <Field
                label="Known hosts"
                hint={
                  <>
                    The git server's SSH public key(s), so this agent's non-interactive clone/push can verify it
                    without a login prompt -- leaving this blank makes an SSH clone fail (there's no terminal to
                    accept an unknown host key). Get it by running{" "}
                    <code>ssh-keyscan -t ed25519 &lt;host&gt;</code> from a machine you trust -- e.g.{" "}
                    <code>ssh-keyscan -t ed25519 github.com</code> -- and pasting its output below.
                  </>
                }
              >
                <Textarea
                  rows={3}
                  placeholder={editTarget ? "•••••••• (stored value hidden)" : "github.com ssh-ed25519 ..."}
                  spellCheck={false}
                  autoComplete="off"
                  className="font-mono"
                  value={sshForm.sshKnownHosts}
                  onChange={(e) => setSshForm((f) => ({ ...f, sshKnownHosts: e.target.value }))}
                />
              </Field>
              {error && <p className="text-sm text-destructive mb-2">{error}</p>}
            </DialogBody>
            <DialogFooter>
              <Button type="button" variant="secondary" onClick={() => setActiveForm(null)}>
                Cancel
              </Button>
              <Button type="submit">Save</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={activeForm === "env"} onOpenChange={(v) => !v && setActiveForm(null)}>
        <DialogContent size="xl" className={helperDialogClass} onEscapeKeyDown={closeHelperOnEscape}>
          <DialogHeader title={editTarget ? `Edit env bundle: ${editTarget.name}` : "New env bundle"} actions={<AskHelperControl insideDialog panelOpen={helperPanelOpen} onPanelOpenChange={setHelperPanelOpen} isAdmin={authMode === "none" || user?.role === "admin"} onCreateHelper={onCreateHelper} placeID="credentials/form" conversationKey={`credentials-${helperSession}`} values={{ kind: "Env", operation: editTarget ? "edit" : "new", message: error, errorKind: formErrorKind }} />} />
          <form className={helperFormClass} onSubmit={submitEnv}>
            <DialogBody>
              <Field label="Name">
                <Input
                  required
                  pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?"
                  maxLength={63}
                  readOnly={!!editTarget}
                  placeholder="github-token"
                  value={envForm.name}
                  onChange={(e) => setEnvForm((f) => ({ ...f, name: e.target.value }))}
                />
              </Field>
              <Field label="Description" hint="Optional. Help agents and people recognize when to use this credential."><Input maxLength={500} placeholder="GitHub token for worker agents: push branches, open PRs" value={envForm.description} onChange={(e) => setEnvForm((f) => ({ ...f, description: e.target.value }))} /></Field>
              <Field label="Environment keys and values" hint={editTarget ? "Existing values are hidden. Leave a row unchanged to keep it; removing a row deletes that key." : "Paste KEY=VALUE lines to add rows. Values are hidden after save."}>
                {!editTarget && (
                  <div className="mb-2 inline-flex rounded-md border border-border p-0.5" role="radiogroup" aria-label="Input mode">
                    <button type="button" role="radio" aria-checked={envMode === "fields"} onClick={() => {
                      if (envMode === "bulk") {
                        try { const rows = parseEnvPaste(envForm.bulkText || ""); setEnvForm((f) => ({ ...f, rows })); setError(""); } catch (err) { setError(err.message, "environment-line"); return; }
                      }
                      setEnvMode("fields");
                    }} className={`px-3 py-1 text-sm font-medium cursor-pointer rounded ${envMode === "fields" ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`}>Fields</button>
                    <button type="button" role="radio" aria-checked={envMode === "bulk"} onClick={() => {
                      const mlKey = firstMultiLineKey(envForm.rows || []);
                      if (mlKey) { setError(`${mlKey} has a multi-line value; use Fields`, "environment-line"); return; }
                      setEnvForm((f) => ({ ...f, bulkText: formatEnvLines(f.rows || []) }));
                      setEnvMode("bulk");
                    }} className={`px-3 py-1 text-sm font-medium cursor-pointer rounded ${envMode === "bulk" ? "bg-accent text-accent-foreground" : "text-muted-foreground hover:bg-muted"}`}>Bulk</button>
                  </div>
                )}
                {envMode === "bulk" && !editTarget ? (
                  <>
                    <Textarea
                      aria-label="Bulk environment variables"
                      rows={8}
                      placeholder={"# One KEY=VALUE per line\nTOKEN=abc123\nexport OTHER=hello"}
                      className="font-mono"
                      value={envForm.bulkText || ""}
                      onChange={(e) => { setEnvForm((f) => ({ ...f, bulkText: e.target.value })); setError(""); }}
                    />
                    <div className="flex flex-wrap items-center gap-2 mt-2">
                      <Button type="button" variant="secondary" size="sm" onClick={() => {
                        try { const rows = parseEnvPaste(envForm.bulkText || ""); setEnvForm((f) => ({ ...f, rows })); setError(""); } catch (err) { setError(err.message, "environment-line"); return; }
                        setEnvMode("fields");
                      }}>Switch to Fields</Button>
                    </div>
                    <p className="text-xs text-muted-foreground mt-1">One KEY=VALUE per line. Blank lines and lines starting with # are ignored. Optional leading &quot;export &quot; is stripped. Quotes around values are removed.</p>
                  </>
                ) : (
                  <>
                    {(envForm.rows || []).map((row, index) => <div className="flex gap-2 mb-2" key={index}>
                      <Input aria-label="Environment key" value={row.key} onPaste={(e) => { const raw = e.clipboardData.getData("text"); if (!/[\r\n=]/.test(raw)) return; e.preventDefault(); try { parseEnvPaste(raw); setEnvForm((f) => ({ ...f, rows: insertPastedRows(f.rows || [], index, raw) })); setError(""); } catch (err) { setError(err.message, "environment-line"); } }} onChange={(e) => setEnvForm((f) => ({ ...f, rows: f.rows.map((r,i) => i===index ? { ...r,key:e.target.value } : r) }))} className="flex-[2] min-w-0 font-mono" />
                      <Input aria-label="Environment value" type={showTyped ? "text" : "password"} placeholder={row.unchanged ? "•••••••• (unchanged)" : "Value"} value={row.value} onChange={(e) => setEnvForm((f) => ({ ...f, rows: f.rows.map((r,i) => i===index ? { ...r,value:e.target.value,unchanged:false } : r) }))} className="flex-[3] min-w-0 font-mono" />
                      <Button type="button" variant="ghost" size="icon" aria-label="Remove row" title="Remove row" onClick={() => setEnvForm((f) => ({ ...f, rows: f.rows.filter((_,i) => i!==index) }))}><Trash2 className="h-4 w-4" /></Button>
                    </div>)}
                    <div className="flex flex-wrap items-center gap-2">
                      <Button type="button" variant="secondary" onClick={() => setEnvForm((f) => ({ ...f, rows: [...(f.rows || []), { key:"", value:"", unchanged:false }] }))}>Add row</Button>
                    </div>
                    <div className="flex flex-wrap items-center gap-4">
                      <span className="text-xs text-muted-foreground">Paste KEY=VALUE lines into a key field to add rows.</span>
                      <label className="text-xs flex items-center gap-1"><Checkbox checked={showTyped} onCheckedChange={(v)=>setShowTyped(v === true)} /> Show values while typing</label>
                    </div>
                  </>
                )}
              </Field>
              {error && <p className="text-sm text-destructive mb-2">{error}</p>}
            </DialogBody>
            <DialogFooter>
              <Button type="button" variant="secondary" onClick={() => setActiveForm(null)}>
                Cancel
              </Button>
              <Button type="submit">Save</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={activeForm === "file"} onOpenChange={(v) => !v && setActiveForm(null)}>
        <DialogContent className={helperDialogClass} onEscapeKeyDown={closeHelperOnEscape}><DialogHeader title={editTarget ? `Edit file credential: ${editTarget.name}` : "New file credential"} actions={<AskHelperControl insideDialog panelOpen={helperPanelOpen} onPanelOpenChange={setHelperPanelOpen} isAdmin={authMode === "none" || user?.role === "admin"} onCreateHelper={onCreateHelper} placeID="credentials/form" conversationKey={`credentials-${helperSession}`} values={{ kind: "File", operation: editTarget ? "edit" : "new", message: error }} />} />
          <form className={helperFormClass} onSubmit={submitFile}><DialogBody>
            <Field label="Name"><Input required={!editTarget} readOnly={!!editTarget} value={fileForm.name} onChange={(e) => setFileForm((f) => ({ ...f, name: e.target.value }))} /></Field>
            <Field label="File name"><Input required value={fileForm.fileName} onChange={(e) => setFileForm((f) => ({ ...f, fileName: e.target.value }))} /></Field>
            <Field label="Description"><Input maxLength={500} value={fileForm.description} onChange={(e) => setFileForm((f) => ({ ...f, description: e.target.value }))} /></Field>
            <Field label="Environment variable (optional)"><Input value={fileForm.envVar} onChange={(e) => setFileForm((f) => ({ ...f, envVar: e.target.value }))} /></Field>
            <Field label="File content" hint={editTarget ? "Stored content is write-only. Leave empty to keep it." : "Content is write-only and will not be shown again."}>
              <input aria-label="Upload file" type="file" onChange={(e) => { const file = e.target.files?.[0]; if (!file) return; const reader = new FileReader(); reader.onload = () => setFileForm((f) => ({ ...f, contentBase64: String(reader.result).split(",")[1] || "" })); reader.readAsDataURL(file); }} />
              <Textarea rows={4} placeholder="Or paste text content" value={fileForm.pasted || ""} onChange={(e) => setFileForm((f) => ({ ...f, pasted: e.target.value, contentBase64: e.target.value ? btoa(unescape(encodeURIComponent(e.target.value))) : "" }))} />
            </Field>
            {error && <p className="text-sm text-destructive mb-2">{error}</p>}
          </DialogBody><DialogFooter><Button type="button" variant="secondary" onClick={() => setActiveForm(null)}>Cancel</Button><Button type="submit">Save</Button></DialogFooter></form>
        </DialogContent>
      </Dialog>

      <Dialog open={activeForm === "registry"} onOpenChange={(v) => !v && setActiveForm(null)}>
        <DialogContent className={helperDialogClass} onEscapeKeyDown={closeHelperOnEscape}>
          <DialogHeader title={editTarget ? `Edit registry credential: ${editTarget.name}` : "New registry credential"} actions={<AskHelperControl insideDialog panelOpen={helperPanelOpen} onPanelOpenChange={setHelperPanelOpen} isAdmin={authMode === "none" || user?.role === "admin"} onCreateHelper={onCreateHelper} placeID="credentials/form" conversationKey={`credentials-${helperSession}`} values={{ kind: "Registry", operation: editTarget ? "edit" : "new", message: error }} />} />
          <form className={helperFormClass} onSubmit={submitRegistry}>
            <DialogBody>
              <Field label="Name">
                <Input
                  required={!editTarget}
                  readOnly={!!editTarget}
                  pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?"
                  maxLength={63}
                  placeholder="ghcr-push"
                  value={registryForm.name}
                  onChange={(e) => setRegistryForm((f) => ({ ...f, name: e.target.value }))}
                />
              </Field>
              <Field label="Description" hint="Optional. Help agents and people recognize when to use this credential."><Input maxLength={500} placeholder="GitHub token for worker agents: push branches, open PRs" value={registryForm.description} onChange={(e) => setRegistryForm((f) => ({ ...f, description: e.target.value }))} /></Field>
              <p className="text-xs text-muted-foreground mb-2">
                Lets the Docker build feature's buildctl push to an authenticated registry instead of only
                the unauthenticated in-cluster one.
              </p>
              <Field label="Server">
                <Input
                  required
                  placeholder="ghcr.io"
                  readOnly={!!editTarget}
                  value={registryForm.registryServer}
                  onChange={(e) => setRegistryForm((f) => ({ ...f, registryServer: e.target.value }))}
                />
              </Field>
              <Field label="Username" hint={editTarget ? "Stored username hidden. Enter both username and password to replace them." : undefined}>
                <Input
                  required={!editTarget}
                  placeholder={editTarget ? "•••••••• (stored value hidden)" : "your-github-username"}
                  type={showTyped ? "text" : "password"}
                  value={registryForm.registryUsername}
                  onChange={(e) => setRegistryForm((f) => ({ ...f, registryUsername: e.target.value }))}
                />
              </Field>
              <Field label="Password" hint={editTarget ? "Stored value hidden. Leave blank to keep username and password." : "(a classic PAT with write:packages, for ghcr.io)"}>
                <Input
                  required={!editTarget}
                  type={showTyped ? "text" : "password"}
                  autoComplete="new-password"
                  value={registryForm.registryPassword}
                  onChange={(e) => setRegistryForm((f) => ({ ...f, registryPassword: e.target.value }))}
                />
              </Field>
              {error && <p className="text-sm text-destructive mb-2">{error}</p>}
            </DialogBody>
            <DialogFooter>
              <Button type="button" variant="secondary" onClick={() => setActiveForm(null)}>
                Cancel
              </Button>
              <Button type="submit">Save</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!shareTarget}
        onOpenChange={(v) => !v && setShareTarget(null)}
        title={`Share credential "${shareTarget?.name}"?`}
        description="Users who attach this credential can read its value from their agent. Unsharing later does not revoke values already copied into existing instances."
        confirmLabel="Share credential"
        destructive={false}
        onConfirm={confirmShare}
      />

      <ConfirmDialog
        open={!!deleteTarget}
        onOpenChange={(v) => !v && setDeleteTarget(null)}
        title={`Delete credential "${deleteTarget?.name}"?`}
        description={(deleteTarget?.usedBy?.length || deleteTarget?.usedByTemplates?.length) ? `Still in use${deleteTarget.usedBy?.length ? ` by agents ${deleteTarget.usedBy.join(", ")}` : ""}${deleteTarget.usedByTemplates?.length ? `${deleteTarget.usedBy?.length ? " and" : " by"} templates ${deleteTarget.usedByTemplates.join(", ")}` : ""}. Detach it from each first.` : undefined}
        onConfirm={confirmDelete}
      />
    </div>
  );
}
