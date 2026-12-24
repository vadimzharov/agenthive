import React from "react";
import { Input, Textarea } from "../ui/input";
import { Checkbox } from "../ui/checkbox";
import { Field } from "../ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../ui/select";
import { Button } from "../ui/button";
import { TriangleAlert } from "lucide-react";
import { SchemaHint } from "../instance-dialog/HintButton";
import { settingValue } from "./schemaDefaults.js";
import { PullCredentialSelect } from "../PullCredentialSelect";
import { surfaceAuthSelectState } from "../../lib/surfaceAuth.js";

// Fallback label for schema settings without one: "userNamespace" -> "User namespace".
function humanize(key) {
  const words = String(key).replace(/([a-z0-9])([A-Z])/g, "$1 $2").replace(/[._-]+/g, " ").trim().toLowerCase();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

function FieldBadge({ children }) {
  return <span className="ml-2 rounded-full border border-border px-2 py-0.5 text-[10px] uppercase tracking-wide text-muted-foreground">{children}</span>;
}

export function SchemaRenderer({ schema = [], values = {}, onChange, disabled = false, showDefaults = false, credentials = [], showPullCredential = false, onNavigate, hideHostFields = false, capabilityId = "", onSurfaceAuthDefault = "password", surfaceAuthAvailable = false, surfaceAuthReason = "" }) {
  function update(key, value) {
    onChange?.(key, value);
  }

  return (
    <div className="space-y-3">
      {schema.map((setting) => {
        const value = settingValue(setting, values, showDefaults);
        const fieldDisabled = disabled || setting.createOnly;
        const flags = (
          <>
            {setting.adminOnly && <FieldBadge>Admin only</FieldBadge>}
            {setting.createOnly && <FieldBadge>Locked after create</FieldBadge>}
            {setting.required && <FieldBadge>Required</FieldBadge>}
          </>
        );
        const label = setting.label || humanize(setting.key);
        const hint = [setting.help, setting.createOnly ? "Set when creating an instance." : "", setting.required ? "Required." : ""].filter(Boolean).join(" ");
        const schemaHint = setting.description ? <SchemaHint description={setting.description} /> : null;

        if (setting.type === "bool") {
          return (
            <div key={setting.key} className="space-y-1">
              <label className="flex items-center gap-2 text-sm">
                <Checkbox checked={value === true} disabled={fieldDisabled} onCheckedChange={(checked) => update(setting.key, checked === true)} />
                <span>{label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}</span>
              </label>
              {hint && <p className="ml-6 text-xs text-muted-foreground">{hint}</p>}
            </div>
          );
        }

        if (setting.type === "enum") {
          return (
            <Field key={setting.key} label={<>{label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}</>} hint={hint}>
              <Select value={value == null ? "" : String(value)} disabled={fieldDisabled} onValueChange={(next) => update(setting.key, next)}>
                <SelectTrigger><SelectValue placeholder="Select…" /></SelectTrigger>
                <SelectContent>{(setting.values || []).map((option) => <SelectItem key={option} value={option}>{option}</SelectItem>)}</SelectContent>
              </Select>
            </Field>
          );
        }

        if (setting.type === "integer") {
          return (
            <Field key={setting.key} label={<>{label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}</>} hint={hint}>
              <Input
                type="number"
                step="1"
                min={setting.min ?? undefined}
                max={setting.max ?? undefined}
                value={value ?? ""}
                disabled={fieldDisabled}
                onChange={(event) => update(setting.key, event.target.value === "" ? undefined : Number(event.target.value))}
              />
            </Field>
          );
        }

        if (setting.type === "image") {
          const image = value || {};
          return (
            <div key={setting.key}>
              <p className="text-sm font-medium">{label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}</p>
              <div className="grid gap-3 sm:grid-cols-2">
                <Field label="Repository" hint={hint}><Input value={image.repository || ""} disabled={fieldDisabled} onChange={(event) => update(setting.key, { ...image, repository: event.target.value })} /></Field>
                <Field label="Tag"><Input value={image.tag || ""} disabled={fieldDisabled} onChange={(event) => update(setting.key, { ...image, tag: event.target.value })} /></Field>
              </div>
              {showPullCredential && <PullCredentialSelect value={image.pullCredential || ""} onChange={(pullCredential) => update(setting.key, { ...image, pullCredential })} onNavigate={onNavigate} onCreateClick={onNavigate} />}
            </div>
          );
        }

        if (setting.type === "resources") {
          const resources = value || {};
          const fields = [
            ["requests.cpu", "CPU request", resources.requests?.cpu],
            ["requests.memory", "Memory request", resources.requests?.memory],
            ["limits.cpu", "CPU limit", resources.limits?.cpu],
            ["limits.memory", "Memory limit", resources.limits?.memory],
          ];
          return (
            <div key={setting.key}>
              <p className="text-sm font-medium">{label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}</p>
              <div className="grid gap-x-4 sm:grid-cols-2">
                {fields.map(([key, fieldLabel, fieldValue]) => (
                  <Field key={key} label={fieldLabel} hint={key === "requests.cpu" ? hint : undefined}>
                    <Input value={fieldValue || ""} disabled={fieldDisabled} onChange={(event) => {
                      const [group, resource] = key.split(".");
                      update(setting.key, { ...resources, [group]: { ...resources[group], [resource]: event.target.value } });
                    }} />
                  </Field>
                ))}
              </div>
            </div>
          );
        }

        if (setting.type === "quota") {
          const quota = value || {};
          const fields = [
            ["pods", "Pods"], ["pvcs", "PVCs"], ["requests.cpu", "CPU requests"],
            ["requests.memory", "Memory requests"], ["limits.memory", "Memory limits"], ["requests.storage", "Storage requests"],
          ];
          return (
            <div key={setting.key}>
              <p className="text-sm font-medium">{label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}</p>
              {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
              <div className="grid gap-x-4 sm:grid-cols-2 lg:grid-cols-3">
                {fields.map(([key, fieldLabel]) => <Field key={key} label={fieldLabel}><Input value={quota[key] || ""} disabled={fieldDisabled} onChange={(event) => update(setting.key, { ...quota, [key]: event.target.value })} /></Field>)}
              </div>
            </div>
          );
        }

        // Password inputs show only what's being typed in this form: the API
        // never returns a stored password (write-only), only passwordSet.
        if (setting.type === "surface") {
          const surface = value || {};
          const authSupported = (capabilityId === "terminal" && setting.key === "tty") || (capabilityId === "browser" && setting.key === "web");
          const authState = surfaceAuthSelectState(surface, surfaceAuthAvailable, surfaceAuthReason);
          return (
            <div key={setting.key} className="rounded-md border border-border p-3">
              <label className="flex items-center gap-2 text-sm font-medium">
                <Checkbox checked={surface.external === true} disabled={fieldDisabled} onCheckedChange={(checked) => update(setting.key, { ...surface, external: checked === true, ...(!surface.auth && checked === true ? { auth: surfaceAuthAvailable ? onSurfaceAuthDefault : "password" } : {}) })} />
                {label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}
              </label>
              {surface.external && <div className="mt-3 grid gap-3 sm:grid-cols-2">
                {!hideHostFields && <Field label="Host" hint={setting.hostAdminOnly ? "Host overrides are restricted by admin settings." : [hint, setting.hostSuffix ? `Leave empty for hive-<id>-${setting.hostSuffix}.<domain>.` : ""].filter(Boolean).join(" ")}><Input value={surface.host || ""} disabled={fieldDisabled || setting.hostAdminOnly} onChange={(event) => update(setting.key, { ...surface, host: event.target.value })} /></Field>}
                {authSupported && <Field label="Protected by" hint={authState.hint}>
                  <Select value={authState.value} disabled={fieldDisabled} onValueChange={(auth) => update(setting.key, { ...surface, auth })}>
                    <SelectTrigger aria-label={`Protected by: ${label}`}><SelectValue /></SelectTrigger>
                    <SelectContent><SelectItem value="agenthive" disabled={authState.agentHiveDisabled}>AgentHive sign-in</SelectItem><SelectItem value="password">Password</SelectItem></SelectContent>
                  </Select>
                </Field>}
                {setting.password && !(capabilityId === "browser" && setting.key === "web") && <Field label="Password"><Input type="password" autoComplete="new-password" value={typeof surface.password === "string" ? surface.password : ""} disabled={fieldDisabled} onChange={(event) => update(setting.key, { ...surface, password: event.target.value })} /></Field>}
              </div>}
            </div>
          );
        }

        if (setting.type === "credentialRefs") {
          const selected = Array.isArray(value) ? value : [];
          const options = credentials.filter((credential) => credential.kind === setting.credentialType);
          const missing = selected.filter((id) => !options.some((credential) => credential.id === id));
          return (
            <Field key={setting.key} label={<>{label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}</>} hint={hint}>
              <div className="space-y-2">
                {options.map((credential) => <label key={credential.id} className="flex items-center gap-2 text-sm"><Checkbox checked={selected.includes(credential.id)} disabled={fieldDisabled} onCheckedChange={(checked) => update(setting.key, checked ? [...selected, credential.id] : selected.filter((id) => id !== credential.id))} />{credential.name}</label>)}
                {missing.map((id) => (
                  <div key={id} className="flex items-start gap-2 rounded-md border border-red-500/60 bg-red-500/[0.06] p-2 text-xs text-red-300">
                    <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <div className="min-w-0 flex-1">
                      <p><span className="font-semibold">{id}</span>: not in your credentials (deleted, or no longer shared with you). Remove it to save.</p>
                      <Button type="button" variant="secondary" size="sm" disabled={fieldDisabled} className="mt-1 h-7 px-2.5 text-xs" onClick={() => update(setting.key, selected.filter((selectedId) => selectedId !== id))}>Remove</Button>
                    </div>
                  </div>
                ))}
                {options.length === 0 && missing.length === 0 && <p className="text-xs text-muted-foreground">No matching credentials.</p>}
              </div>
            </Field>
          );
        }

        if (setting.type === "secret") {
          return <Field key={setting.key} label={<>{label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}</>} hint={hint}><Input type="password" autoComplete="new-password" value={typeof value === "string" ? value : ""} disabled={fieldDisabled} onChange={(event) => update(setting.key, event.target.value)} /></Field>;
        }

        if (setting.type === "textarea") {
          return <Field key={setting.key} label={<>{label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}</>} hint={hint}><Textarea value={value || ""} disabled={fieldDisabled} onChange={(event) => update(setting.key, event.target.value)} /></Field>;
        }

        if (setting.type === "stringArray") {
          const items = Array.isArray(value) ? value : [];
          return <Field key={setting.key} label={<>{label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}</>} hint={[hint, "Enter one name per line."].filter(Boolean).join(" ")}><Textarea value={items.join("\n")} disabled={fieldDisabled} onChange={(event) => update(setting.key, event.target.value.split("\n").map((item) => item.trim()).filter(Boolean))} /></Field>;
        }

        return (
          <Field key={setting.key} label={<>{label}{flags}{schemaHint && <span className="ml-1">{schemaHint}</span>}</>} hint={hint}>
            <Input value={value ?? ""} disabled={fieldDisabled} maxLength={setting.max || undefined} pattern={setting.pattern || undefined} onChange={(event) => update(setting.key, event.target.value)} />
          </Field>
        );
      })}
    </div>
  );
}
