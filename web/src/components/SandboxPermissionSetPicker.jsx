import React, { useEffect, useState } from "react";
import { api } from "../lib/api";
import { PermissionRulesTable } from "./PermissionRulesTable";

export function SandboxPermissionSetPicker({ value = [], onChange }) {
  const [sets, setSets] = useState([]); const [error, setError] = useState("");
  useEffect(() => { let live = true; api.getSandboxPermissionSets().then((rows) => { if (live) setSets(rows); }).catch((e) => { if (live) setError(e.message); }); return () => { live = false; }; }, []);
  return <section className="mt-4 rounded-lg border border-border p-3"><h3 className="text-sm font-semibold">Sandbox permission sets</h3><p className="mt-1 text-xs text-muted-foreground">Selected rules apply in this agent’s sandbox namespace.</p>{error && <p role="alert" className="mt-2 text-xs text-destructive">{error}</p>}
    {sets.length === 0 ? <p className="mt-2 text-xs text-muted-foreground">No permission sets are available.</p> : <div className="mt-2 space-y-2">{sets.map((set) => <div key={set.name} className="rounded border border-border p-2 text-sm"><label className="flex items-center gap-2"><input type="checkbox" checked={value.includes(set.name)} onChange={(e) => onChange(e.target.checked ? [...value, set.name] : value.filter((n) => n !== set.name))} />{set.name}</label><span className="ml-6 block text-xs text-muted-foreground">{set.description}</span><PermissionRulesTable rules={set.rules} /></div>)}</div>}
  </section>;
}
