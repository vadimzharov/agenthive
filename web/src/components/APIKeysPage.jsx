import React, { useEffect, useState } from "react";
import { Copy, Plus, Trash2 } from "lucide-react";
import { Card } from "./ui/card";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Input } from "./ui/input";
import { Field } from "./ui/label";
import { Button } from "./ui/button";
import { PageHeader } from "./ui/PageHeader";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "./ui/select";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { api } from "../lib/api";
import { ownerLabel } from "../lib/owner";
import { modeHasUsers } from "../lib/authModes";
import { DEFAULT_EXPIRY_DAYS, MAX_EXPIRY_DAYS, resolveAPIKeyExpiry, validateAPIKeyExpiry } from "../lib/apiKeyExpiry";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";

function formatDate(value) {
  if (!value) return "—";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleString();
}

export function APIKeysPage({ user, authMode, onCreateHelper }) {
  const [keys, setKeys] = useState([]);
  const [error, setError] = useState("");
  const [expiryError, setExpiryError] = useState("");
  const [loading, setLoading] = useState(true);
  const [createOpen, setCreateOpen] = useState(false);
  const [form, setForm] = useState({ name: "", scope: "read-only", expiryDays: DEFAULT_EXPIRY_DAYS });
  const [formError, setFormError] = useState("");
  const [saving, setSaving] = useState(false);
  const [expiry, setExpiry] = useState({ defaultExpiryDays: DEFAULT_EXPIRY_DAYS, maxExpiryDays: MAX_EXPIRY_DAYS });
  const [expiryLoading, setExpiryLoading] = useState(true);
  const [revealedKey, setRevealedKey] = useState("");
  const [revealError, setRevealError] = useState("");
  const [copied, setCopied] = useState(false);
  const [revokeTarget, setRevokeTarget] = useState(null);
  const isAdmin = authMode === "none" || user?.role === "admin";

  useEffect(() => {
    refresh();
  }, []);

  useEffect(() => {
    let active = true;
    api.getAPIKeyExpirySettings().then((settings) => {
      if (active) {
        setExpiry(resolveAPIKeyExpiry(settings));
        setExpiryError("");
      }
    }).catch((err) => {
      if (active) {
        setExpiry({ defaultExpiryDays: DEFAULT_EXPIRY_DAYS, maxExpiryDays: MAX_EXPIRY_DAYS });
        setExpiryError(`Failed to load expiry settings: ${err.message}`);
      }
    }).finally(() => {
      if (active) setExpiryLoading(false);
    });
    return () => { active = false; };
  }, []);

  useEffect(() => {
    if (createOpen && !expiryLoading) {
      setForm((value) => ({ ...value, expiryDays: expiry.defaultExpiryDays || DEFAULT_EXPIRY_DAYS }));
    }
  }, [createOpen, expiry, expiryLoading]);

  async function refresh() {
    try {
      setKeys(await api.listAPIKeys());
      setError("");
    } catch (err) {
      setError(`Failed to load API keys: ${err.message}`);
    } finally {
      setLoading(false);
    }
  }

  function openCreate() {
    setForm({ name: "", scope: "read-only", expiryDays: expiryLoading ? "" : expiry.defaultExpiryDays || DEFAULT_EXPIRY_DAYS });
    setFormError("");
    setCreateOpen(true);
  }

  async function submitCreate(event) {
    event.preventDefault();
    setFormError("");
    const days = Number(form.expiryDays);
    const maxDays = Number(expiry.maxExpiryDays) || MAX_EXPIRY_DAYS;
    const validationError = validateAPIKeyExpiry(form.expiryDays, maxDays);
    if (validationError) {
      setFormError(validationError);
      return;
    }
    setSaving(true);
    try {
      const expiresAt = new Date(Date.now() + days * 24 * 60 * 60 * 1000).toISOString();
      const created = await api.createAPIKey({ name: form.name, scope: form.scope, expiresAt });
      setCreateOpen(false);
      setRevealedKey(created.key || "");
      setRevealError("");
      setCopied(false);
      await refresh();
    } catch (err) {
      setFormError(err.message);
    } finally {
      setSaving(false);
    }
  }

  async function copyKey() {
    try {
      await navigator.clipboard.writeText(revealedKey);
      setCopied(true);
      setRevealError("");
    } catch (err) {
      setRevealError(err.message || "Could not copy the key.");
    }
  }

  async function revokeKey() {
    await api.revokeAPIKey(revokeTarget.id);
    setRevokeTarget(null);
    await refresh();
  }

  if (!modeHasUsers(authMode)) return null;

  return (
    <div>
      <PageHeader title="API keys" subtitle="Create and revoke bearer keys for programmatic access. Key values are shown only once." actions={<><Button onClick={openCreate} className="shrink-0"><Plus className="h-4 w-4" /> Create key</Button><AskHelperControl isAdmin={isAdmin} onCreateHelper={onCreateHelper} placeID="api-keys/list" conversationKey="api-keys-list" values={{ entryCount: keys.length, message: error || expiryError }} /></>} />
      {error && <p className="text-sm text-destructive mb-4">{error}</p>}
      {expiryError && <p className="text-sm text-destructive mb-4">{expiryError}</p>}
      <Card className="overflow-hidden">
        <Table>
          <Thead><Tr><Th>Name</Th><Th>Scope</Th>{isAdmin && <Th>Owner</Th>}<Th>Created</Th><Th>Expires</Th><Th title="Last used (updated at most once per hour)">Last used</Th><Th>Status</Th><Th></Th></Tr></Thead>
          <Tbody>
            {loading ? <Tr><Td colSpan={isAdmin ? 8 : 7} className="text-muted-foreground">Loading…</Td></Tr> : keys.length === 0 ? <Tr><Td colSpan={isAdmin ? 8 : 7} className="text-muted-foreground">No API keys created yet.</Td></Tr> : keys.map((key) => (
              <Tr key={key.id}>
                <Td className="font-medium">{key.name}</Td>
                <Td>{key.scope}</Td>
                {isAdmin && <Td className="text-muted-foreground" title={key.owner}>{ownerLabel(key.owner)}</Td>}
                <Td className="text-muted-foreground whitespace-nowrap">{formatDate(key.createdAt)}</Td>
                <Td className="text-muted-foreground whitespace-nowrap">{formatDate(key.expiresAt)}</Td>
                <Td className="text-muted-foreground whitespace-nowrap">{formatDate(key.lastUsed)}</Td>
                <Td>{key.status === "expired" ? <span className="rounded-full bg-amber-950 px-2.5 py-0.5 text-xs font-medium text-amber-300">Expired</span> : key.status === "inactive" ? <span className="rounded-full bg-red-950 px-2.5 py-0.5 text-xs font-medium text-red-300">Inactive</span> : "Active"}</Td>
                <Td className="text-right"><Button variant="danger" size="sm" onClick={() => setRevokeTarget(key)}><Trash2 className="h-3.5 w-3.5" /> Revoke</Button></Td>
              </Tr>
            ))}
          </Tbody>
        </Table>
      </Card>

      <Dialog open={createOpen} onOpenChange={(open) => !saving && setCreateOpen(open)}>
        <DialogContent>
          <DialogHeader title="Create API key" description="Choose a name, access scope, and lifetime for this key." />
          <form onSubmit={submitCreate}>
            <DialogBody className="space-y-4">
              <Field label="Name"><Input required maxLength={64} value={form.name} onChange={(event) => setForm((value) => ({ ...value, name: event.target.value }))} /></Field>
              <Field label="Scope"><Select value={form.scope} onValueChange={(scope) => setForm((value) => ({ ...value, scope }))}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent><SelectItem value="read-only">Read-only</SelectItem><SelectItem value="full">Full access</SelectItem></SelectContent></Select></Field>
              <Field label={`Expiry (days, maximum ${expiry.maxExpiryDays || MAX_EXPIRY_DAYS})`}><Input type="number" min="1" max={expiry.maxExpiryDays || MAX_EXPIRY_DAYS} required disabled={expiryLoading} value={form.expiryDays} onChange={(event) => setForm((value) => ({ ...value, expiryDays: event.target.value }))} /></Field>
              {formError && <p className="text-sm text-destructive">{formError}</p>}
            </DialogBody>
            <DialogFooter><Button type="button" variant="secondary" onClick={() => setCreateOpen(false)} disabled={saving}>Cancel</Button><Button type="submit" disabled={saving || expiryLoading}>{saving ? "Creating…" : "Create key"}</Button></DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog open={!!revealedKey} onOpenChange={(open) => { if (!open) { setRevealedKey(""); setCopied(false); setRevealError(""); } }}>
        <DialogContent onEscapeKeyDown={(event) => { event.preventDefault(); }} onInteractOutside={(event) => { event.preventDefault(); }}>
          <DialogHeader title="Your API key" description="This key is shown only once. Store it now; AgentHive keeps only a hash." />
          <DialogBody className="space-y-3">
            <div className="flex gap-2"><Input readOnly value={revealedKey} className="font-mono" /><Button type="button" variant="secondary" onClick={copyKey}><Copy className="h-4 w-4" />{copied ? "Copied" : "Copy"}</Button></div>
            {revealError && <p className="text-sm text-destructive">{revealError}</p>}
          </DialogBody>
          <DialogFooter><Button onClick={() => { setRevealedKey(""); setCopied(false); setRevealError(""); }}>Done</Button></DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={!!revokeTarget}
        onOpenChange={(open) => !open && setRevokeTarget(null)}
        title="Revoke API key?"
        description={revokeTarget ? `The key “${revokeTarget.name}” will stop working immediately.` : ""}
        confirmLabel="Revoke key"
        onConfirm={revokeKey}
      />
    </div>
  );
}
