import React, { useEffect, useState } from "react";
import { api } from "../lib/api";
import { pullCredentialIsUnknown } from "./pullCredentialState.js";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./ui/select";

export function PullCredentialSelect({ value = "", onChange, disabled = false, label = "Pull credential", onCreateClick }) {
  const [credentials, setCredentials] = useState([]);
  const [error, setError] = useState("");
  useEffect(() => {
    let active = true;
    api.listPullCandidateCredentials().then((items) => { if (active) setCredentials(items || []); })
      .catch((err) => { if (active) setError(err.message); });
    return () => { active = false; };
  }, []);
  const unknown = pullCredentialIsUnknown(value, credentials);
  return <div className="mt-3">
    <label className="block text-sm font-medium">{label}</label>
    {unknown ? <>
      <p className="mt-1 rounded-md border border-amber-500/40 bg-amber-500/5 px-3 py-2 text-sm">{value}</p>
      <p className="mt-1 text-xs text-amber-600">This credential is unavailable (deleted or no longer admin-owned). It is preserved until changed.</p>
    </> : <Select value={value || "none"} disabled={disabled || !!error} onValueChange={(next) => onChange(next === "none" ? "" : next)}>
      <SelectTrigger className="mt-1"><SelectValue placeholder="None" /></SelectTrigger>
      <SelectContent>
        <SelectItem value="none">None</SelectItem>
        {credentials.map((credential) => <SelectItem key={credential.id} value={credential.id} title={credential.description || undefined}>{credential.name}{credential.registryServer ? ` · ${credential.registryServer}` : ""}{credential.description ? ` · ${credential.description}` : ""}</SelectItem>)}
      </SelectContent>
    </Select>}
    <p className="mt-1 text-xs text-muted-foreground">Admin-owned registry credentials only. Use a pull-only account. <a className="text-accent hover:underline" href="/credentials" onClick={(event) => { if (onCreateClick) { event.preventDefault(); onCreateClick({ type: "credentials" }); } }}>Create one on the Credentials page</a>.</p>
    {error && <p className="mt-1 text-xs text-destructive">Could not load pull credentials: {error}</p>}
  </div>;
}
