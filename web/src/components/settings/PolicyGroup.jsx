import React, { useEffect, useState } from "react";
import { Switch } from "../ui/switch";
import { Checkbox } from "../ui/checkbox";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "../ui/select";
import { api } from "../../lib/api";
import { SettingCard, SettingRow } from "./SettingCard";
import { useSettingForm } from "./useSettingForm";

export function PolicyGroup({ authMode }) {
  return <>
    {authMode === "none" && <p className="rounded-lg border border-border bg-muted/30 px-5 py-3 text-sm text-muted-foreground">Sign-in is off (<code>auth.mode: none</code>), so everyone is an admin and these limits have no effect.</p>}
    <UserFieldsCard />
    <NodeSchedulingCard />
    <CustomPodLabelsCard />
  </>;
}

const CLUSTER_DEFAULT_RC = "__cluster_default__";
const SWITCHES = [
  ["allowHostnameOverrides", "Hostname overrides", "Let users type their own hostnames instead of the generated ones."],
  ["allowBuildkit", "BuildKit", "Let users turn on the in-agent image builder."],
  ["allowK8sSandbox", "Kubernetes sandbox", "Let users give an agent its own sandbox namespace."],
];
const gatingValue = (s) => ({
  allowHostnameOverrides: !!s.allowHostnameOverrides,
  allowBuildkit: !!s.allowBuildkit,
  allowK8sSandbox: !!s.allowK8sSandbox,
  allowedRuntimeClasses: s.allowedRuntimeClasses || [],
  defaultRuntimeClass: s.defaultRuntimeClass || CLUSTER_DEFAULT_RC,
});

// Which agent fields non-admins may set (#228). Off by default: non-admins
// use the defaults and may only turn BuildKit or the sandbox off.
function UserFieldsCard() {
  const [runtimeClasses, setRuntimeClasses] = useState([]);
  const form = useSettingForm(gatingValue({}));
  useEffect(() => {
    form.load(Promise.all([api.getUserFieldGatingSettings().catch(() => ({})), api.listRuntimeClasses().catch(() => [])]).then(([s, rcs]) => { setRuntimeClasses(rcs || []); return gatingValue(s); }));
  }, []);
  const v = form.value;
  const save = () => form.save(async (cur) => gatingValue(await api.setUserFieldGatingSettings({ ...cur, defaultRuntimeClass: cur.defaultRuntimeClass === CLUSTER_DEFAULT_RC ? "" : cur.defaultRuntimeClass })));
  const toggleRC = (name) => form.update((cur) => ({ ...cur, allowedRuntimeClasses: cur.allowedRuntimeClasses.includes(name) ? cur.allowedRuntimeClasses.filter((r) => r !== name) : [...cur.allowedRuntimeClasses, name] }));
  return <SettingCard id="user-fields" title="What users may set" help="Fields a non-admin can change in the create and edit forms. Admins can always set everything." form={form} onSave={save}>
    {SWITCHES.map(([key, label, help]) => <SettingRow key={key} label={label} help={help}>
      <Switch aria-label={label} checked={v[key]} onCheckedChange={(on) => form.update((cur) => ({ ...cur, [key]: on }))} stateLabels={["Off", "Allowed"]} />
    </SettingRow>)}
    <SettingRow label="Runtime classes" help="Classes users may pick. With none ticked, only the default is allowed.">
      {runtimeClasses.length === 0 ? <p className="text-xs text-muted-foreground">No runtime classes on this cluster.</p> : <div className="flex flex-wrap gap-x-5 gap-y-2">
        {runtimeClasses.map((rc) => <label key={rc.name} className="flex items-center gap-2 text-sm"><Checkbox checked={v.allowedRuntimeClasses.includes(rc.name)} onCheckedChange={() => toggleRC(rc.name)} />{rc.name} <span className="text-xs text-muted-foreground">({rc.handler})</span></label>)}
      </div>}
    </SettingRow>
    <SettingRow label="Default runtime class" help="New agents get it when none is picked, also an admin's.">
      <Select value={v.defaultRuntimeClass} onValueChange={(defaultRuntimeClass) => form.update((cur) => ({ ...cur, defaultRuntimeClass }))}>
        <SelectTrigger className="max-w-sm" aria-label="Default runtime class"><SelectValue /></SelectTrigger>
        <SelectContent>
          <SelectItem value={CLUSTER_DEFAULT_RC}>— cluster default —</SelectItem>
          {runtimeClasses.map((rc) => <SelectItem key={rc.name} value={rc.name}>{rc.name} ({rc.handler})</SelectItem>)}
        </SelectContent>
      </Select>
    </SettingRow>
  </SettingCard>;
}

function NodeSchedulingCard() {
  const form = useSettingForm(false);
  useEffect(() => { form.load(api.getNodeSchedulingSettings().then((s) => s.allowNodeScheduling === true)); }, []);
  const save = () => form.save(async (allowed) => (await api.setNodeSchedulingSettings(allowed)).allowNodeScheduling === true);
  return <SettingCard id="node-scheduling" title="Node scheduling" form={form} onSave={save}>
    <SettingRow label="Node selectors and tolerations" help="Let agents be placed on selected or tainted nodes. Turning this off marks agents that have them Update available; updating an agent removes them.">
      <Switch aria-label="Node selectors and tolerations" checked={form.value} onCheckedChange={form.update} stateLabels={["Off", "Allowed"]} />
    </SettingRow>
  </SettingCard>;
}

function CustomPodLabelsCard() {
  const form = useSettingForm(false);
  useEffect(() => { form.load(api.getCustomPodLabelsSettings().then((s) => s.allowCustomPodLabels === true)); }, []);
  const save = () => form.save(async (allowed) => (await api.setCustomPodLabelsSettings(allowed)).allowCustomPodLabels === true);
  return <SettingCard id="custom-pod-labels" title="Custom pod labels" form={form} onSave={save}>
    <SettingRow label="Allow custom labels" help="Let users add Kubernetes labels to agent pods. Labels can affect selectors and policy rules, so this is off by default. Turning it off marks labeled agents Update available; updating an agent removes the pod labels.">
      <Switch aria-label="Allow custom pod labels" checked={form.value} onCheckedChange={form.update} stateLabels={["Off", "Allowed"]} />
    </SettingRow>
  </SettingCard>;
}
