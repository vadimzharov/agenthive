import React, { useEffect, useState } from "react";
import { KeyRound, Trash2 } from "lucide-react";
import { Card } from "./ui/card";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Input, Textarea } from "./ui/input";
import { Field } from "./ui/label";
import { Button } from "./ui/button";
import { api } from "../lib/api";

function parseEnvLines(raw) {
  const out = {};
  for (const line of raw.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const idx = trimmed.indexOf("=");
    if (idx === -1) continue;
    out[trimmed.slice(0, idx).trim()] = trimmed.slice(idx + 1);
  }
  return out;
}

export function CredentialsPage() {
  const [creds, setCreds] = useState([]);
  const [error, setError] = useState("");
  const [activeForm, setActiveForm] = useState(null); // null | "ssh" | "env"
  const [sshForm, setSshForm] = useState({ name: "", sshPrivateKey: "", sshPublicKey: "", sshKnownHosts: "" });
  const [envForm, setEnvForm] = useState({ name: "", envValuesRaw: "" });

  useEffect(() => {
    refresh();
  }, []);

  async function refresh() {
    try {
      setCreds(await api.listCredentials());
    } catch (err) {
      setError(`Failed to load: ${err.message}`);
    }
  }

  async function submitSSH(ev) {
    ev.preventDefault();
    await submit({ name: sshForm.name, kind: "ssh", ...sshForm });
  }

  async function submitEnv(ev) {
    ev.preventDefault();
    await submit({ name: envForm.name, kind: "env", envValues: parseEnvLines(envForm.envValuesRaw) });
  }

  async function submit(payload) {
    setError("");
    try {
      await api.createCredential(payload);
      setActiveForm(null);
      setSshForm({ name: "", sshPrivateKey: "", sshPublicKey: "", sshKnownHosts: "" });
      setEnvForm({ name: "", envValuesRaw: "" });
      await refresh();
    } catch (err) {
      setError(err.message);
    }
  }

  async function handleDelete(name) {
    if (!confirm(`Delete credential "${name}"?`)) return;
    try {
      await api.deleteCredential(name);
      await refresh();
    } catch (err) {
      alert(`Failed to delete: ${err.message}`);
    }
  }

  return (
    <div>
      <div className="mb-6">
        <h2 className="text-lg font-semibold">Credentials</h2>
        <p className="text-sm text-muted-foreground mt-0.5">
          Saved once, attached to any number of instances from the instance form's SSH/env fields.
          Values are never shown again after creation -- only the name and (for env bundles) which keys
          it sets.
        </p>
      </div>

      <Card className="p-5">
        <Table>
          <Thead>
            <Tr>
              <Th>Name</Th>
              <Th>Kind</Th>
              <Th>Details</Th>
              <Th></Th>
            </Tr>
          </Thead>
          <Tbody>
            {creds.length === 0 ? (
              <Tr>
                <Td colSpan={4} className="text-muted-foreground">
                  No credentials saved yet.
                </Td>
              </Tr>
            ) : (
              creds.map((c) => (
                <Tr key={c.name}>
                  <Td className="font-medium">{c.name}</Td>
                  <Td>{c.kind}</Td>
                  <Td className="text-muted-foreground">
                    {c.kind === "env" ? (c.envKeys || []).join(", ") : "deploy keypair"}
                  </Td>
                  <Td className="text-right">
                    <Button variant="danger" size="sm" onClick={() => handleDelete(c.name)}>
                      <Trash2 className="h-3.5 w-3.5" /> Delete
                    </Button>
                  </Td>
                </Tr>
              ))
            )}
          </Tbody>
        </Table>

        <div className="flex gap-2 mt-4">
          <Button variant="secondary" size="sm" onClick={() => setActiveForm(activeForm === "ssh" ? null : "ssh")}>
            <KeyRound className="h-3.5 w-3.5" /> + New SSH key
          </Button>
          <Button variant="secondary" size="sm" onClick={() => setActiveForm(activeForm === "env" ? null : "env")}>
            + New env bundle
          </Button>
        </div>

        {activeForm === "ssh" && (
          <form onSubmit={submitSSH} className="rounded-lg border border-border p-4 mt-3">
            <h3 className="font-semibold text-sm mb-2">New SSH key</h3>
            <Field label="Name">
              <Input
                required
                pattern="[a-z0-9]([-a-z0-9]*[a-z0-9])?"
                maxLength={63}
                placeholder="github-deploy-key"
                value={sshForm.name}
                onChange={(e) => setSshForm((f) => ({ ...f, name: e.target.value }))}
              />
            </Field>
            <p className="text-xs text-muted-foreground mb-2">
              A dedicated deploy keypair for opencode's own git clone/push -- not your real ~/.ssh.
            </p>
            <Field label="Private key">
              <Textarea
                required
                rows={4}
                placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                value={sshForm.sshPrivateKey}
                onChange={(e) => setSshForm((f) => ({ ...f, sshPrivateKey: e.target.value }))}
              />
            </Field>
            <Field label="Public key">
              <Textarea
                rows={2}
                value={sshForm.sshPublicKey}
                onChange={(e) => setSshForm((f) => ({ ...f, sshPublicKey: e.target.value }))}
              />
            </Field>
            <Field label="known_hosts">
              <Textarea
                rows={3}
                placeholder="github.com ssh-ed25519 ..."
                value={sshForm.sshKnownHosts}
                onChange={(e) => setSshForm((f) => ({ ...f, sshKnownHosts: e.target.value }))}
              />
            </Field>
            <div className="flex justify-end gap-2 mt-3">
              <Button type="button" variant="secondary" onClick={() => setActiveForm(null)}>
                Cancel
              </Button>
              <Button type="submit">Save</Button>
            </div>
          </form>
        )}

        {activeForm === "env" && (
          <form onSubmit={submitEnv} className="rounded-lg border border-border p-4 mt-3">
            <h3 className="font-semibold text-sm mb-2">New env bundle</h3>
            <Field label="Name">
              <Input
                required
                pattern="[a-z0-9]([-a-z0-9]*[a-z0-9])?"
                maxLength={63}
                placeholder="github-token"
                value={envForm.name}
                onChange={(e) => setEnvForm((f) => ({ ...f, name: e.target.value }))}
              />
            </Field>
            <Field label="One KEY=VALUE per line">
              <Textarea
                required
                rows={5}
                placeholder="GH_TOKEN=ghp_..."
                value={envForm.envValuesRaw}
                onChange={(e) => setEnvForm((f) => ({ ...f, envValuesRaw: e.target.value }))}
              />
            </Field>
            <div className="flex justify-end gap-2 mt-3">
              <Button type="button" variant="secondary" onClick={() => setActiveForm(null)}>
                Cancel
              </Button>
              <Button type="submit">Save</Button>
            </div>
          </form>
        )}

        {error && <p className="text-sm text-destructive mt-3">{error}</p>}
      </Card>
    </div>
  );
}
