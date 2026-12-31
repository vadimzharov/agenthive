import React, { useEffect, useState } from "react";
import { Input } from "../ui/input";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "../ui/select";
import { api } from "../../lib/api";
import { SettingCard, SettingRow } from "./SettingCard";
import { useSettingForm } from "./useSettingForm";

export function StorageGroup() {
  return <>
    <StorageClassCard />
    <VolumeSizesCard />
  </>;
}

// Radix Select rejects an item value of "", so "the cluster's default
// StorageClass" needs a stand-in value.
const CLUSTER_DEFAULT = "__cluster_default__";

function StorageClassCard() {
  const [classes, setClasses] = useState([]);
  const form = useSettingForm(CLUSTER_DEFAULT);
  useEffect(() => {
    form.load(api.getStorageClassSettings().then((s) => { setClasses(s.storageClasses || []); return s.storageClassName || CLUSTER_DEFAULT; }));
  }, []);
  const save = () => form.save(async (value) => (await api.setStorageClassSettings(value === CLUSTER_DEFAULT ? "" : value)).storageClassName || CLUSTER_DEFAULT);
  return <SettingCard id="storage-class" title="StorageClass" form={form} onSave={save}>
    <SettingRow label="StorageClass" help="Used for every persistent volume of a new agent: config, data, workspace and capability volumes. Existing agents keep theirs.">
      <Select value={form.value} onValueChange={form.update}>
        <SelectTrigger className="max-w-sm" aria-label="StorageClass"><SelectValue /></SelectTrigger>
        <SelectContent>
          <SelectItem value={CLUSTER_DEFAULT}>— cluster default —</SelectItem>
          {classes.map((c) => <SelectItem key={c.name} value={c.name}>{c.name}{c.isDefault ? " (cluster default)" : ""}</SelectItem>)}
        </SelectContent>
      </Select>
    </SettingRow>
  </SettingCard>;
}

const SIZES = [
  ["storageConfigSize", "Config", "Agent configuration and login state."],
  ["storageDataSize", "Data", "The agent's data directory."],
  ["storageWorkspaceSize", "Workspace", "Repositories and work files."],
  ["storageHomeSize", "Home folder", "Limit of an agent's temporary home folder. Node disk, used only when needed. Agents without their own size get the new default with Update and Restart."],
  ["temporaryWorkspaceSize", "Temporary workspace", "Size of the emptyDir workspace of a task agent that doesn't keep its workspace."],
];

function VolumeSizesCard() {
  const form = useSettingForm({ storageConfigSize: "", storageDataSize: "", storageWorkspaceSize: "", storageHomeSize: "", temporaryWorkspaceSize: "" });
  useEffect(() => { form.load(api.getStorageDefaults()); }, []);
  const save = () => form.save((settings) => api.setStorageDefaults(settings));
  return <SettingCard id="volume-sizes" title="Default volume sizes" help="Kubernetes quantities, for example 10Gi. Existing agents keep their sizes, except the home folder — agents without their own size get the new default with Update and Restart." form={form} onSave={save}>
    {SIZES.map(([key, label, help]) => <SettingRow key={key} label={label} help={help} htmlFor={`size-${key}`}>
      <Input id={`size-${key}`} className="max-w-[12rem]" value={form.value[key] ?? ""} onChange={(e) => { const v = e.target.value; form.update((s) => ({ ...s, [key]: v })); }} />
    </SettingRow>)}
  </SettingCard>;
}
