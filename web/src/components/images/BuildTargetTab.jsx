import React, { useState } from "react";
import { Save } from "lucide-react";
import { api } from "../../lib/api";
import { Card } from "../ui/card";
import { Input } from "../ui/input";
import { Field } from "../ui/label";
import { Button } from "../ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../ui/select";

export function BuildTargetTab({ target, setTarget, credentials, onSaved, onNavigate }) {
  const [checking, setChecking] = useState(false);
  const [saving, setSaving] = useState(false);
  const [result, setResult] = useState(null);
  const [error, setError] = useState("");
  async function check() {
    setChecking(true);
    setResult(null);
    setError("");
    try {
      setResult(await api.checkImageBuildTarget());
    } catch (e) {
      setError(e.message);
    } finally {
      setChecking(false);
    }
  }
  async function save() {
    setSaving(true);
    setError("");
    try {
      onSaved(
        await api.setImageBuildTarget({
          registry: target.registry.trim(),
          credential: target.credential,
        }),
      );
    } catch (e) {
      setError(e.message);
    } finally {
      setSaving(false);
    }
  }
  return (
    <div className="grid gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(260px,1fr)]">
      <Card className="p-5 space-y-4">
        <h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">
          Where builds push
        </h3>
        <Field label="Registry prefix">
          <Input
            value={target.registry}
            onChange={(e) => setTarget({ ...target, registry: e.target.value })}
            placeholder="registry.example.com/team/project"
          />
          <p className="text-xs text-muted-foreground mt-1">
            Every recipe pushes to this prefix and its repository. Nodes must be able to pull from
            this registry.
          </p>
        </Field>
        <Field label="Push credential">
          <Select
            value={target.credential || "none"}
            onValueChange={(credential) =>
              setTarget({
                ...target,
                credential: credential === "none" ? "" : credential,
              })
            }
          >
            <SelectTrigger>
              <SelectValue placeholder="Select a registry credential" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="none">Select a registry credential</SelectItem>
              {credentials.map((credential) => (
                <SelectItem key={credential.id} value={credential.id}>
                  {credential.name} · {credential.registryServer}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <p className="text-xs text-muted-foreground mt-1">
            Only registry credentials are listed.{" "}
            <button
              className="text-accent underline"
              onClick={() => onNavigate({ type: "credentials" })}
            >
              New credential
            </button>
          </p>
        </Field>
        <p className="rounded-md border border-sky-500/40 bg-sky-500/5 p-3 text-xs text-sky-200">
          Use an account that can push here. When adding a built image to the toolbox catalog,
          select a separate pull-only credential.
        </p>
        {error && (
          <p role="alert" className="text-sm text-red-400">
            {error}
          </p>
        )}
        {result && (
          <p
            role="status"
            className={`text-sm ${result.ok && result.pushGranted ? "text-emerald-400" : "text-red-400"}`}
          >
            {result.ok
              ? `Access ok${result.pushGranted ? " · push granted" : " · push not granted"}`
              : result.error || "Access check failed"}
            {result.error ? `: ${result.error}` : ""}
          </p>
        )}
        <div className="flex items-center justify-between border-t border-border pt-4">
          <span className="text-xs text-muted-foreground">
            {result?.ok ? "✓ Checked without exposing credential values." : ""}
          </span>
          <div className="flex gap-2">
            <Button
              variant="secondary"
              disabled={checking || !target.registry || !target.credential}
              onClick={check}
            >
              {checking ? "Checking…" : "Check access"}
            </Button>
            <Button disabled={saving} onClick={save}>
              <Save className="h-4 w-4" />
              Save
            </Button>
          </div>
        </div>
      </Card>
      <Card className="p-5">
        <h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-4">
          Where builds run
        </h3>
        <dl className="space-y-3 text-sm">
          <Fact label="Namespace" value="agenthive-builds" />
          <Fact label="Architecture" value={target.architecture || "Reported by AgentHive API"} />
          <Fact label="Kept" value="Jobs and logs for 24 h; the last 50 build records" />
        </dl>
      </Card>
    </div>
  );
}
function Fact({ label, value }) {
  return (
    <div className="grid grid-cols-[100px_1fr] gap-3">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="font-mono text-xs">{value}</dd>
    </div>
  );
}
