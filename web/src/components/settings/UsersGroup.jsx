import React, { useEffect, useState } from "react";
import { ArrowRightLeft, Trash2 } from "lucide-react";
import { Table, Thead, Th, Tbody, Tr, Td } from "../ui/table";
import { Field } from "../ui/label";
import { Input } from "../ui/input";
import { Button } from "../ui/button";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "../ui/select";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "../ui/dialog";
import { api } from "../../lib/api";
import { quotaOwnerSuggestions } from "../../lib/agentQuota";
import { ownerLabel } from "../../lib/owner";
import { SettingCard, SettingRow, CardBody } from "./SettingCard";
import { useSettingForm } from "./useSettingForm";
import { quotaRows, setRowLimit, removeOverride, rowsError, quotaPayload, LIMIT_DEFAULT, LIMIT_NONE, LIMIT_NUMBER } from "./quotaRows";

export function UsersGroup({ authMode }) {
  return <>
    <QuotaOwnersCard authMode={authMode} />
    <APIKeyLifetimeCard />
  </>;
}

// What the Move dialog moves, and the count columns of the Owners table.
const KIND_LABELS = [
  ["instances", "Agents"],
  ["credentials", "Credentials"],
  ["repositories", "Repositories"],
  ["savedConfigs", "Saved configs"],
];
const COUNT_COLUMNS = KIND_LABELS.slice(1);

// Agent quota and owners (#1195): everyone who owns something, with an Agent
// limit column, and every limit override even when its subject owns nothing.
// Save stores the default limit and the overrides together
// (PUT /api/settings/agent-quota); Move to… is an immediate action.
function QuotaOwnersCard({ authMode }) {
  const quotasOn = authMode !== "none";
  const [owners, setOwners] = useState([]);
  const [from, setFrom] = useState(null);
  const form = useSettingForm({ defaultLimit: "", rows: [] });

  function fetchAll() {
    return Promise.all([quotasOn ? api.getAgentQuotaSettings() : Promise.resolve({ defaultLimit: null, overrides: {} }), api.listOwners()]).then(([settings, list]) => {
      setOwners(list || []);
      return { defaultLimit: settings.defaultLimit == null ? "" : String(settings.defaultLimit), rows: quotaRows(list || [], settings.overrides || {}) };
    });
  }
  useEffect(() => { form.load(fetchAll()); }, [authMode]);

  // After a move the owner list changes; keep each row's limit (saved and
  // edited) and refresh the counts.
  async function refreshOwners() {
    try {
      const list = (await api.listOwners()) || [];
      setOwners(list);
      form.commit((st) => {
        const limits = new Map(st.rows.map((r) => [r.subject, r.limit]));
        const rows = quotaRows(list, quotaPayload(st.defaultLimit, st.rows).overrides).map((r) => (limits.has(r.subject) && !r.readOnly ? { ...r, limit: limits.get(r.subject) } : r));
        return { ...st, rows };
      });
    } catch (err) { form.setError(err.message); }
  }

  const st = form.value;
  const problem = quotasOn ? rowsError(st.defaultLimit, st.rows) : "";
  const save = () => form.save(async (cur) => {
    const saved = await api.setAgentQuotaSettings(quotaPayload(cur.defaultLimit, cur.rows));
    return { defaultLimit: saved.defaultLimit == null ? "" : String(saved.defaultLimit), rows: quotaRows(owners, saved.overrides || {}) };
  });
  const setLimit = (subject, limit) => form.update((cur) => ({ ...cur, rows: setRowLimit(cur.rows, subject, limit) }));
  const targets = owners.filter((o) => o.canSignIn && o.subject !== "none:");

  return <SettingCard id="quota-owners" title="Agent quota and owners" help="Everyone who owns something, and how many agents each may have at once." form={form} onSave={save} saveDisabled={!!problem}>
    {quotasOn ? <SettingRow label="Default limit" htmlFor="quota-default" help="Agents a user may have at once. Admins are never limited; finished task agents don't count. Empty means no limit. Override it per user in the table.">
      <Input id="quota-default" type="number" min="0" max="10000" className="max-w-[10rem]" placeholder="No limit" value={st.defaultLimit} onChange={(e) => { const defaultLimit = e.target.value; form.update((cur) => ({ ...cur, defaultLimit })); }} />
    </SettingRow> : <SettingRow label="Agent limits" help="Limits need sign-in.">
      <p className="text-sm text-muted-foreground">Quotas are off when sign-in is off (<code>auth.mode: none</code>).</p>
    </SettingRow>}
    <CardBody className="border-t border-border">
      {st.rows.length === 0 ? <p className="text-sm text-muted-foreground">Nothing is owned yet.</p> : <Table>
        <Thead><Tr>
          <Th className="min-w-[12rem]">Identity</Th><Th className="w-14 text-right">Agents</Th>{quotasOn && <Th className="w-[13rem]">Agent limit</Th>}
          {COUNT_COLUMNS.map(([, label]) => <Th key={label} className="w-16 text-right">{label}</Th>)}<Th className="w-20" />
        </Tr></Thead>
        <Tbody>{st.rows.map((r) => <Tr key={r.subject}>
          <Td>
            <div className="font-medium">{r.name || ownerLabel(r.subject)}{r.admin && <span className="ml-2 text-xs font-normal text-muted-foreground">admin</span>}</div>
            <div className="break-all text-xs text-muted-foreground"><code>{r.subject}</code>{r.email && r.name && r.name !== r.email ? ` · ${r.email}` : ""}</div>
            {r.owner && !r.owner.canSignIn && !r.unowned && <div className="mt-0.5 text-xs text-amber-400">Can't sign in with the current auth mode</div>}
            {r.orphan && <div className="mt-0.5 text-xs text-muted-foreground">Owns nothing yet</div>}
          </Td>
          <Td className="text-right tabular-nums" title={r.owner && r.owner.instances !== r.agentsUsed ? `${r.owner.instances} owned; ${r.agentsUsed} count toward the limit` : undefined}>{r.agentsUsed}</Td>
          {quotasOn && <Td>{r.admin ? <span className="text-sm text-muted-foreground">admin · no limit</span> : r.unowned ? <span className="text-sm text-muted-foreground">—</span> : <LimitCell subject={r.subject} limit={r.limit} defaultLimit={st.defaultLimit} onChange={(limit) => setLimit(r.subject, limit)} />}</Td>}
          {COUNT_COLUMNS.map(([key]) => <Td key={key} className="text-right tabular-nums">{r.owner?.[key] || 0}</Td>)}
          <Td className="text-right whitespace-nowrap">
            {r.owner && <Button variant="ghost" size="icon" title="Move to…: move everything this identity owns to another one" aria-label={`Move to… (${r.subject})`} onClick={() => setFrom(r.owner)}><ArrowRightLeft className="h-3.5 w-3.5" /></Button>}
            {r.orphan && <Button variant="ghost" size="icon" title="Remove limit" aria-label={`Remove limit for ${r.subject}`} onClick={() => form.update((cur) => ({ ...cur, rows: removeOverride(cur.rows, r.subject) }))}><Trash2 className="h-3.5 w-3.5" /></Button>}
          </Td>
        </Tr>)}</Tbody>
      </Table>}
      {quotasOn && <AddLimit owners={owners} rows={st.rows} defaultLimit={st.defaultLimit} onAdd={setLimit} />}
      {problem && form.dirty && <p role="alert" className="mt-3 text-sm text-destructive">{problem}</p>}
      <p className="mt-3 text-xs text-muted-foreground"><ArrowRightLeft className="inline h-3 w-3" /> <b>Move to…</b> moves an identity's agents, credentials, repositories and saved configs to another identity right away; it isn't part of Save. Use it after switching <code>auth.mode</code>, which gives every user a new identity.</p>
    </CardBody>
    {from && <MoveOwnerDialog from={from} targets={targets.filter((t) => t.subject !== from.subject)} onClose={(moved) => { setFrom(null); if (moved) refreshOwners(); }} />}
  </SettingCard>;
}

// LimitCell: Default / No limit / Number, with a number field for Number.
function LimitCell({ subject, limit, defaultLimit, onChange }) {
  const defaultText = String(defaultLimit ?? "").trim() === "" ? "no limit" : defaultLimit;
  return <div className="flex items-center gap-2">
    <Select value={limit.mode} onValueChange={(mode) => onChange({ mode, value: mode === LIMIT_NUMBER ? limit.value : "" })}>
      <SelectTrigger className="h-8 w-[8.5rem]" aria-label={`Agent limit for ${subject}`}><SelectValue /></SelectTrigger>
      <SelectContent>
        <SelectItem value={LIMIT_DEFAULT}>Default ({defaultText})</SelectItem>
        <SelectItem value={LIMIT_NONE}>No limit</SelectItem>
        <SelectItem value={LIMIT_NUMBER}>Number</SelectItem>
      </SelectContent>
    </Select>
    {limit.mode === LIMIT_NUMBER && <Input type="number" min="0" max="10000" className="h-8 w-16" aria-label={`Agent limit number for ${subject}`} value={limit.value} onChange={(e) => onChange({ mode: LIMIT_NUMBER, value: e.target.value })} />}
  </div>;
}

// AddLimit: a limit for someone who isn't in the table, or a new limit for
// someone who is.
function AddLimit({ owners, rows, defaultLimit, onAdd }) {
  const [subject, setSubject] = useState("");
  const [limit, setLimit] = useState({ mode: LIMIT_NUMBER, value: "" });
  const s = subject.trim();
  const listed = rows.find((r) => r.subject === s);
  const blocked = !s || listed?.readOnly || (limit.mode === LIMIT_NUMBER && limit.value.trim() === "");
  return <div className="mt-4 border-t border-border pt-4">
    <label htmlFor="quota-add-subject" className="text-sm font-medium text-foreground">Add limit for…</label>
    <p className="mt-0.5 text-xs text-muted-foreground">The identity's subject, for example <code>local:alice</code>. Someone who hasn't signed in or created anything yet isn't in the table.</p>
    <div className="mt-2 flex flex-wrap items-center gap-2">
      <Input id="quota-add-subject" list="quota-owner-suggestions" className="h-8 w-72" value={subject} placeholder="local:alice" onChange={(e) => setSubject(e.target.value)} />
      <datalist id="quota-owner-suggestions">{quotaOwnerSuggestions(owners).map((o) => <option key={o.subject} value={o.subject}>{o.name || o.subject}</option>)}</datalist>
      <LimitCell subject={s || "new identity"} limit={limit} defaultLimit={defaultLimit} onChange={setLimit} />
      <Button variant="secondary" size="sm" disabled={blocked} onClick={() => { onAdd(s, limit); setSubject(""); setLimit({ mode: LIMIT_NUMBER, value: "" }); }}>{listed ? "Set limit" : "Add"}</Button>
      {listed?.readOnly && <span className="text-xs text-muted-foreground">{listed.admin ? "Admins are never limited." : "No one signs in as this identity."}</span>}
    </div>
  </div>;
}

function APIKeyLifetimeCard() {
  const form = useSettingForm({ defaultExpiryDays: 30, maxExpiryDays: 90 });
  useEffect(() => { form.load(api.getAPIKeyExpirySettings().then((s) => ({ defaultExpiryDays: String(s.defaultExpiryDays), maxExpiryDays: String(s.maxExpiryDays) }))); }, []);
  const save = () => form.save(async (v) => { const s = await api.setAPIKeyExpirySettings({ defaultExpiryDays: Number(v.defaultExpiryDays), maxExpiryDays: Number(v.maxExpiryDays) }); return { defaultExpiryDays: String(s.defaultExpiryDays), maxExpiryDays: String(s.maxExpiryDays) }; });
  const field = (key) => <Input id={`key-${key}`} type="number" min="1" className="max-w-[10rem]" value={form.value[key]} onChange={(e) => { const val = e.target.value; form.update((v) => ({ ...v, [key]: val })); }} />;
  return <SettingCard id="api-key-lifetime" title="API key lifetime" form={form} onSave={save}>
    <SettingRow label="Default (days)" htmlFor="key-defaultExpiryDays" help="Lifetime of a new API key unless its creator picks another.">{field("defaultExpiryDays")}</SettingRow>
    <SettingRow label="Maximum (days)" htmlFor="key-maxExpiryDays" help="The longest lifetime a user may request.">{field("maxExpiryDays")}</SettingRow>
  </SettingCard>;
}

function RekeyList({ result }) {
  return (
    <ul className="text-xs space-y-1">
      {KIND_LABELS.filter(([key]) => (result[key] || []).length > 0).map(([key, label]) => (
        <li key={key}>
          <span className="font-medium">{label}:</span> {result[key].join(", ")}
        </li>
      ))}
    </ul>
  );
}

function MoveOwnerDialog({ from, targets, onClose }) {
  const [to, setTo] = useState("");
  const [preview, setPreview] = useState(null);
  const [conflicts, setConflicts] = useState(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(null);

  async function run(dryRun) {
    setError("");
    setConflicts(null);
    setBusy(true);
    try {
      const { status, body } = await api.rekeyOwner(from.subject, to.trim(), dryRun);
      if (status === 409) {
        setPreview(null);
        setConflicts(body);
      } else if (dryRun) {
        setPreview(body.moved);
      } else {
        setDone(body.moved);
      }
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  }

  const nothing = (r) => KIND_LABELS.every(([key]) => (r[key] || []).length === 0);

  return (
    <Dialog open onOpenChange={(open) => !open && onClose(!!done)}>
      <DialogContent>
        <DialogHeader title={`Move everything owned by ${from.name || ownerLabel(from.subject)}`} />
        <DialogBody>
          <p className="text-xs text-muted-foreground mb-3">
            Moves every agent, credential, repository and saved config owned by <code className="break-all">{from.subject}</code>{" "}
            to another identity. Agents keep running; nothing is restarted. Shared credentials and repositories stay shared.
          </p>
          {done ? (
            nothing(done) ? (
              <p className="text-sm">Nothing was left to move.</p>
            ) : (
              <>
                <p className="text-sm mb-2">Moved:</p>
                <RekeyList result={done} />
              </>
            )
          ) : (
            <>
              <Field label="New owner" hint="the identity's subject">
                <Input
                  list="owner-move-targets"
                  value={to}
                  placeholder="local:alice or jwt:https://issuer#sub"
                  onChange={(e) => {
                    setTo(e.target.value);
                    setPreview(null);
                    setConflicts(null);
                  }}
                />
                <datalist id="owner-move-targets">
                  {targets.map((t) => (
                    <option key={t.subject} value={t.subject}>
                      {[t.name, t.email].filter(Boolean).join(" · ") || ownerLabel(t.subject)}
                    </option>
                  ))}
                </datalist>
              </Field>
              {preview &&
                (nothing(preview) ? (
                  <p className="text-sm text-muted-foreground mt-2">Nothing to move.</p>
                ) : (
                  <div className="mt-2">
                    <p className="text-sm mb-1">Will move:</p>
                    <RekeyList result={preview} />
                  </div>
                ))}
              {conflicts && (
                <div className="mt-2 text-destructive">
                  <p className="text-sm mb-1">{conflicts.error}</p>
                  {conflicts.conflicts && <RekeyList result={conflicts.conflicts} />}
                </div>
              )}
              {error && <p className="text-sm text-destructive mt-2">{error}</p>}
            </>
          )}
        </DialogBody>
        <DialogFooter>
          {done ? (
            <Button onClick={() => onClose(true)}>Close</Button>
          ) : (
            <>
              <Button type="button" variant="secondary" onClick={() => onClose(false)}>
                Cancel
              </Button>
              <Button type="button" variant="secondary" disabled={busy || !to.trim()} onClick={() => run(true)}>
                Preview
              </Button>
              <Button type="button" disabled={busy || !preview || nothing(preview)} onClick={() => run(false)}>
                {busy ? "Moving…" : "Move"}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
