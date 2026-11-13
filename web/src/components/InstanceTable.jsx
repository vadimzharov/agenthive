import React, { useState } from "react";
import { Pencil, Trash2, ExternalLink, KeyRound, Check, FileText } from "lucide-react";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Button } from "./ui/button";
import { PhaseBadge } from "./ui/badge";
import { api } from "../lib/api";

export function InstanceTable({ instances, loading, error, onEdit, onDelete, onViewTaskOutput }) {
  if (error) {
    return <p className="text-sm text-destructive px-4 py-6">Failed to load: {error}</p>;
  }
  if (loading) {
    return <p className="text-sm text-muted-foreground px-4 py-6">Loading…</p>;
  }
  if (instances.length === 0) {
    return <p className="text-sm text-muted-foreground px-4 py-6">No instances yet.</p>;
  }

  return (
    <Table>
      <Thead>
        <Tr>
          <Th>Name</Th>
          <Th>Agent</Th>
          <Th>Phase</Th>
          <Th>Image</Th>
          <Th>URL</Th>
          <Th>IDE</Th>
          <Th>Terminal</Th>
          <Th></Th>
        </Tr>
      </Thead>
      <Tbody>
        {instances.map((inst) => (
          <InstanceRow
            key={inst.spec.name}
            inst={inst}
            onEdit={onEdit}
            onDelete={onDelete}
            onViewTaskOutput={onViewTaskOutput}
          />
        ))}
      </Tbody>
    </Table>
  );
}

function InstanceRow({ inst, onEdit, onDelete, onViewTaskOutput }) {
  const image = `${inst.spec.imageRepository || ""}:${inst.spec.imageTag || ""}`;
  // Only ever fetched on click, never as part of loading this row/table --
  // see Provisioner.GetPasswords's doc comment on why this is the one
  // deliberate exception to "a password never round-trips back out of
  // this dashboard". "copied"/"copyError" are transient, local to this
  // row, and reset on the next click rather than lingering.
  const [copying, setCopying] = useState(false);
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState("");

  async function handleCopyPassword() {
    setCopyError("");
    setCopying(true);
    try {
      const pw = await api.getInstancePasswords(inst.spec.name);
      await navigator.clipboard.writeText(pw.serverPassword || "");
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      setCopyError(err.message);
    } finally {
      setCopying(false);
    }
  }

  return (
    <Tr>
      <Td className="font-medium">{inst.spec.name}</Td>
      <Td className="text-muted-foreground">{inst.spec.agentType || "opencode"}</Td>
      <Td>
        <PhaseBadge phase={inst.phase} title={inst.message || ""} />
      </Td>
      <Td className="font-mono text-xs text-muted-foreground">{image}</Td>
      <Td>
        <LinkOrDash href={inst.url} />
      </Td>
      <Td>
        <LinkOrDash href={inst.codeServerUrl} />
      </Td>
      <Td>
        <LinkOrDash href={inst.opencodeTerminalUrl} />
      </Td>
      <Td className="text-right whitespace-nowrap">
        {inst.pending ? (
          <span className="text-xs text-muted-foreground">Creating…</span>
        ) : (
          <>
            {copyError && <span className="mr-2 text-xs text-destructive">{copyError}</span>}
            {inst.spec.mode === "task" ? (
              <Button variant="secondary" size="sm" onClick={() => onViewTaskOutput(inst)}>
                <FileText className="h-3.5 w-3.5" /> View output
              </Button>
            ) : (
              <Button
                variant="secondary"
                size="sm"
                title="Copy this instance's web UI / terminal password to the clipboard. Username: admin"
                onClick={handleCopyPassword}
                disabled={copying}
              >
                {copied ? <Check className="h-3.5 w-3.5" /> : <KeyRound className="h-3.5 w-3.5" />}
                {copied ? "Copied" : "Copy password"}
              </Button>
            )}
            <Button variant="secondary" size="sm" className="ml-2" onClick={() => onEdit(inst)}>
              <Pencil className="h-3.5 w-3.5" /> Edit
            </Button>
            <Button variant="danger" size="sm" className="ml-2" onClick={() => onDelete(inst.spec.name)}>
              <Trash2 className="h-3.5 w-3.5" /> Delete
            </Button>
          </>
        )}
      </Td>
    </Tr>
  );
}

function LinkOrDash({ href }) {
  if (!href) return <span className="text-muted-foreground">—</span>;
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener"
      className="inline-flex items-center gap-1 text-accent hover:underline"
    >
      {href} <ExternalLink className="h-3 w-3" />
    </a>
  );
}
