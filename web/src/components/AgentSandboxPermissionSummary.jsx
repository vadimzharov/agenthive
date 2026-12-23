import React, { useEffect, useState } from "react";
import { api } from "../lib/api";
export function AgentSandboxPermissionSummary({ capabilities }) {
  const names = capabilities?.["k8s-sandbox"]?.permissionSets || [];
  const [sets, setSets] = useState([]);
  useEffect(() => { let live=true; api.getSandboxPermissionSets().then((rows)=>{if(live)setSets(rows);}).catch(()=>{});return()=>{live=false;}; }, []);
  if (!capabilities?.["k8s-sandbox"]) return null;
  const attached=sets.filter((set)=>names.includes(set.name));
  return <section className="rounded-lg border border-border p-4"><h3 className="font-semibold">Sandbox permissions</h3><p className="mt-1 text-xs text-muted-foreground">Default sandbox access plus attached permission sets.</p>{attached.length===0?<p className="mt-2 text-sm text-muted-foreground">Default sandbox permissions only.</p>:attached.map((set)=><div key={set.name} className="mt-3"><b className="text-sm">{set.name}</b><pre className="mt-1 whitespace-pre-wrap text-xs text-muted-foreground">{JSON.stringify(set.rules,null,2)}</pre></div>)}</section>;
}
