import React, { useEffect, useState } from "react";
import { Plus, Trash2, ChevronRight } from "lucide-react";
import { Input } from "../ui/input";
import { Button } from "../ui/button";
import { Switch } from "../ui/switch";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "../ui/select";
import { api } from "../../lib/api";
import { SettingCard, SettingRow } from "./SettingCard";
import { useSettingForm } from "./useSettingForm";

export function RoutingGroup({ onOpenNetwork }) {
  return <>
    <div className="flex items-center justify-between gap-4 rounded-lg border border-border bg-muted/30 px-5 py-3 text-sm">
      <span className="text-muted-foreground">Fleet ingress, agent egress and egress presets have their own page.</span>
      <a href="/network" onClick={(e) => { if (onOpenNetwork && !e.metaKey && !e.ctrlKey) { e.preventDefault(); onOpenNetwork(); } }} className="shrink-0 font-medium text-accent hover:underline">Open Network →</a>
    </div>
    <DomainCard />
    <RoutesCard />
  </>;
}

// The domain is a form convenience (AgentSettingsStore.GetDomain): saving it
// changes what the create dialog suggests, never an existing agent.
function DomainCard() {
  const form = useSettingForm({ domain: "", exposeByDefault: false, surfaceAuthDefault: "password" });
  useEffect(() => { form.load(api.getDomainSettings().then((s) => ({ domain: s.domain || "", exposeByDefault: !!s.exposeByDefault, surfaceAuthDefault: s.surfaceAuthDefault || "password" }))); }, []);
  const save = () => form.save(async (v) => { const s = await api.setDomainSettings(v.domain.trim(), v.exposeByDefault, v.surfaceAuthDefault); return { domain: s.domain || "", exposeByDefault: !!s.exposeByDefault, surfaceAuthDefault: s.surfaceAuthDefault || "password" }; });
  return <SettingCard id="domain" title="Domain" form={form} onSave={save}>
    <SettingRow label="Domain" htmlFor="settings-domain" help={<>Generated hostnames are <code>hive-&lt;id&gt;-&lt;surface&gt;.&lt;domain&gt;</code>. Leave it blank to type hostnames by hand.</>}>
      <Input id="settings-domain" className="max-w-sm" placeholder="apps.example.com" value={form.value.domain} onChange={(e) => { const domain = e.target.value; form.update((v) => ({ ...v, domain })); }} />
    </SettingRow>
    <SettingRow label="Public hostname by default" help="New agents get a generated hostname unless the create form turns it off. When off, the create form chooses which surfaces get one.">
      <Switch aria-label="Public hostname by default" checked={form.value.exposeByDefault} onCheckedChange={(exposeByDefault) => form.update((v) => ({ ...v, exposeByDefault }))} stateLabels={["Off", "On"]} />
    </SettingRow>
    <SettingRow label="Protection for new URLs" help="The create form uses this for new terminal, browser, opencode web UI and capability surface URLs. Existing agents do not change.">
      <Select value={form.value.surfaceAuthDefault} onValueChange={(surfaceAuthDefault) => form.update((v) => ({ ...v, surfaceAuthDefault }))}>
        <SelectTrigger className="max-w-sm" aria-label="Protection for new URLs"><SelectValue /></SelectTrigger>
        <SelectContent><SelectItem value="agenthive">AgentHive sign-in</SelectItem><SelectItem value="password">Password</SelectItem></SelectContent>
      </Select>
    </SettingRow>
  </SettingCard>;
}

const ROUTE_TYPES = [
  { value: "httpRoute", label: "HTTPRoute (Gateway API)" },
  { value: "ingress", label: "Ingress" },
];

const routingValue = (s) => ({
  type: s.type || "httpRoute",
  parentRefs: (s.parentRefs || []).map((r) => ({ name: r.name || "", namespace: r.namespace || "", sectionName: r.sectionName || "" })),
  ingressClassName: s.ingressClassName || "",
  labels: s.labels || [],
  annotations: s.annotations || [],
});

// Ingress or HTTPRoute for every agent URL, plus labels and annotations on
// every route (internal/instances/routing.go). Options of the type that
// isn't selected stay while editing but aren't saved.
function RoutesCard() {
  const [isDefault, setIsDefault] = useState(false);
  const [advanced, setAdvanced] = useState(false);
  const form = useSettingForm(routingValue({}));
  useEffect(() => { form.load(api.getRoutingSettings().then((s) => { setIsDefault(!!s.isDefault); return routingValue(s); })); }, []);
  const v = form.value;
  const set = (key) => (next) => form.update((cur) => ({ ...cur, [key]: typeof next === "function" ? next(cur[key]) : next }));
  const save = () => form.save(async (cur) => {
    const s = await api.setRoutingSettings({ type: cur.type, parentRefs: cur.type === "httpRoute" ? cur.parentRefs : [], ingressClassName: cur.type === "ingress" ? cur.ingressClassName : "", labels: cur.labels, annotations: cur.annotations });
    setIsDefault(false);
    return routingValue(s);
  });
  const extra = v.labels.length + v.annotations.length;
  return <SettingCard id="routes" title="Agent routes" help={<>Applies to new agents, and to existing agents on their next update: switching the type then swaps their HTTPRoutes for Ingresses, or back.{isDefault && " Nothing saved yet: showing the built-in defaults."}</>} form={form} onSave={save}>
    <SettingRow label="Route type" help="Gateway API HTTPRoute, or a classic Ingress.">
      <Select value={v.type} onValueChange={set("type")}>
        <SelectTrigger className="max-w-sm" aria-label="Route type"><SelectValue /></SelectTrigger>
        <SelectContent>{ROUTE_TYPES.map((t) => <SelectItem key={t.value} value={t.value}>{t.label}</SelectItem>)}</SelectContent>
      </Select>
    </SettingRow>
    {v.type === "httpRoute" ? <SettingRow label="Gateway parentRefs" help="The Gateway every agent's HTTPRoute attaches to. At least one is required.">
      <div className="space-y-2">
        {v.parentRefs.map((r, i) => <div key={i} className="grid grid-cols-1 items-center gap-2 sm:grid-cols-[1fr_1fr_1fr_auto]">
          {[["name", "Gateway", "my-gateway"], ["namespace", "Namespace (optional)", "gateway-system"], ["sectionName", "Section (optional)", "https"]].map(([key, label, ph]) => <Input key={key} aria-label={label} placeholder={ph} value={r[key]} onChange={(e) => { const val = e.target.value; set("parentRefs")((rs) => rs.map((x, idx) => (idx === i ? { ...x, [key]: val } : x))); }} />)}
          <Button variant="ghost" size="icon" title="Remove parentRef" aria-label="Remove parentRef" onClick={() => set("parentRefs")((rs) => rs.filter((_, idx) => idx !== i))}><Trash2 className="h-3.5 w-3.5" /></Button>
        </div>)}
        <Button variant="secondary" size="sm" onClick={() => set("parentRefs")((rs) => [...rs, { name: "", namespace: "", sectionName: "" }])}><Plus className="h-4 w-4" /> Add parentRef</Button>
      </div>
    </SettingRow> : <SettingRow label="Ingress class" htmlFor="ingress-class" help="Blank keeps the chart default (nginx).">
      <Input id="ingress-class" className="max-w-sm" placeholder="nginx" value={v.ingressClassName} onChange={(e) => set("ingressClassName")(e.target.value)} />
    </SettingRow>}
    <div className="border-t border-border px-5 py-3">
      <button type="button" aria-expanded={advanced} onClick={() => setAdvanced((a) => !a)} className="flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground">
        <ChevronRight className={`h-4 w-4 transition-transform ${advanced ? "rotate-90" : ""}`} /> Advanced: additional labels and annotations {extra ? `(${extra} set)` : "(none set)"}
      </button>
    </div>
    {advanced && <>
      <SettingRow label="Labels" help="Added to every route AgentHive creates."><KeyValueList title="Label" rows={v.labels} onChange={set("labels")} /></SettingRow>
      <SettingRow label="Annotations" help="Added to every route. For Ingress they merge with the chart's defaults (cert-manager issuer, nginx timeouts); the same key overrides."><KeyValueList title="Annotation" rows={v.annotations} onChange={set("annotations")} /></SettingRow>
    </>}
  </SettingCard>;
}

function KeyValueList({ title, rows, onChange }) {
  return <div className="space-y-2">
    {rows.map((r, i) => <div key={i} className="grid grid-cols-1 items-center gap-2 sm:grid-cols-[1fr_1.5fr_auto]">
      <Input aria-label={`${title} key ${i + 1}`} value={r.key} placeholder="key" onChange={(e) => { const key = e.target.value; onChange((rs) => rs.map((x, idx) => (idx === i ? { ...x, key } : x))); }} />
      <Input aria-label={`${title} value ${i + 1}`} value={r.value} placeholder="value" onChange={(e) => { const value = e.target.value; onChange((rs) => rs.map((x, idx) => (idx === i ? { ...x, value } : x))); }} />
      <Button variant="ghost" size="icon" title="Remove" aria-label={`Remove ${title.toLowerCase()} ${i + 1}`} onClick={() => onChange((rs) => rs.filter((_, idx) => idx !== i))}><Trash2 className="h-3.5 w-3.5" /></Button>
    </div>)}
    <Button variant="secondary" size="sm" onClick={() => onChange((rs) => [...rs, { key: "", value: "" }])}><Plus className="h-4 w-4" /> Add {title.toLowerCase()}</Button>
  </div>;
}
