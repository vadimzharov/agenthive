import React, { useCallback, useEffect, useRef, useState } from "react";
import { Plus, Pencil, MoreVertical, KeyRound, Trash2, ExternalLink } from "lucide-react";
import { Card } from "./ui/card";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Button } from "./ui/button";
import { PageHeader } from "./ui/PageHeader";
import { Badge } from "./ui/badge";
import { Checkbox } from "./ui/checkbox";
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "./ui/dropdown-menu";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { WebhookSecretDialog } from "./WebhookSecretDialog";
import { WebhookHistory } from "./WebhookHistory";
import { api } from "../lib/api";
import { DOCS } from "../lib/docsLinks";
import { cn } from "../lib/utils";
import { canManageWebhook, DELIVERY_BADGE, lastDeliveryStatus, webhookEnabledUpdate, webhookSecretRotationRequest } from "../lib/webhookList";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";


function formatTime(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  const now = new Date();
  const diff = now - d;
  if (diff < 60_000) return "just now";
  if (diff < 3600_000) return `${Math.floor(diff / 60_000)}m ago`;
  if (diff < 86400_000) return `${Math.floor(diff / 3600_000)}h ago`;
  return d.toLocaleDateString();
}

function targetLabel(w) {
  const t = w.target;
  if (t.agent) return t.agent.name ? `Task on ${t.agent.name}` : "Task on this agent";
  if (t.template) return t.template.name ? `New agent from ${t.template.name}` : "New agent from template";
  return "";
}

export function WebhooksPage({ user, authMode, onNavigate, onCreateHelper }) {
  const [webhooks, setWebhooks] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [deleteTarget, setDeleteTarget] = useState(null);
  const [rotateTarget, setRotateTarget] = useState(null);
  const [secretResult, setSecretResult] = useState(null);
  const [expandedId, setExpandedId] = useState(null);
  const refreshTimerRef = useRef(null);

  const refresh = useCallback(async () => {
    try {
      const list = await api.listWebhooks();
      setWebhooks(Array.isArray(list) ? list : []);
      setError("");
    } catch (err) {
      setError(`Failed to load webhooks: ${err.message}`);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    refresh();
    refreshTimerRef.current = setInterval(refresh, 10_000);
    return () => {
      if (refreshTimerRef.current) clearInterval(refreshTimerRef.current);
    };
  }, [refresh]);

  const handleToggle = async (webhook) => {
    try {
      await api.updateWebhook(webhook.id, webhookEnabledUpdate(webhook, !webhook.enabled));
      refresh();
    } catch (err) {
      setError(err.message);
    }
  };

  const handleDelete = async () => {
    if (!deleteTarget) return;
    try {
      await api.deleteWebhook(deleteTarget.id);
      setDeleteTarget(null);
      refresh();
    } catch (err) {
      setError(err.message);
    }
  };

  const handleRotate = async (generate, pastedSecret) => {
    if (!rotateTarget) return;
    try {
      const result = await api.rotateWebhookSecret(rotateTarget.id, webhookSecretRotationRequest(generate, pastedSecret));
      setSecretResult({ webhookId: rotateTarget.id, secret: result.secret });
      setRotateTarget(null);
      refresh();
    } catch (err) {
      setError(err.message);
    }
  };

  const isAdmin = authMode === "none" || user?.role === "admin";

  if (loading) return <div className="text-muted-foreground">Loading…</div>;

  const emptyState = webhooks.length === 0;

  return (
    <div>
      <PageHeader title="Webhooks" subtitle={<>Let other systems start work on your agents. <a href={DOCS.webhooks} target="_blank" rel="noopener" className="text-accent hover:underline">Documentation</a></>} actions={<>{!isAdmin && <Button onClick={() => onNavigate({ type: "webhook-detail", id: "new" })}><Plus className="h-4 w-4" /> New webhook</Button>}<AskHelperControl isAdmin={isAdmin} onCreateHelper={onCreateHelper} placeID="webhooks/list" conversationKey="webhooks-list" values={{ webhookCount: webhooks.length, message: error }} /></>} />

      {error && (
        <div className="mb-4 p-3 rounded-lg border border-red-900/50 bg-red-950/30 text-red-300 text-sm">{error}</div>
      )}

      {secretResult && (
        <WebhookSecretDialog
          secret={secretResult.secret}
          onClose={() => setSecretResult(null)}
          webhookId={secretResult.webhookId}
        />
      )}

      <RotateSecretConfirmDialog target={rotateTarget} onCancel={() => setRotateTarget(null)} onRotate={handleRotate} />

      {deleteTarget && (
        <ConfirmDialog
          title="Delete webhook"
          description={`Delete "${deleteTarget.name}"? This cannot be undone.`}
          confirmLabel="Delete"
          variant="destructive"
          open={!!deleteTarget}
          onOpenChange={(open) => !open && setDeleteTarget(null)}
          onConfirm={handleDelete}
        />
      )}

      {emptyState ? (
        <Card className="p-10 text-center">
          <div className="text-muted-foreground mb-2">
            <svg className="h-10 w-10 mx-auto mb-3 text-muted-foreground/50" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5">
              <path d="M13 2L3 14h9l-1 8 10-12h-9l1-8z" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
          </div>
          <h3 className="text-lg font-medium mb-2">No webhooks yet</h3>
          <p className="text-muted-foreground text-sm mb-6 max-w-sm mx-auto">
            Create a webhook to let GitHub, GitLab, Alertmanager or any other system start work on your agents.
          </p>
          <Button onClick={() => onNavigate({ type: "webhook-detail", id: "new" })}>
            <Plus className="h-4 w-4" /> New webhook
          </Button>
        </Card>
      ) : (
        <Table>
          <Thead>
            <Tr>
              <Th>Name</Th>
              <Th>Runs</Th>
              <Th>Last request</Th>
              <Th className="text-center">Enabled</Th>
              <Th className="w-24">Actions</Th>
            </Tr>
          </Thead>
          <Tbody>
            {webhooks.map((wh) => {
              const status = lastDeliveryStatus(wh);
              const last = wh.status?.history?.[0] || null;
              const isOwner = wh.owner === user?.subject;
              const canEdit = canManageWebhook(user, wh);

              return (
                <React.Fragment key={wh.id}>
                  <Tr className="cursor-pointer" onClick={() => setExpandedId(expandedId === wh.id ? null : wh.id)}>
                    <Td>
                      <div>
                        <div className="font-medium flex items-center gap-2">
                          {wh.name}
                          {!wh.hasSecret && (
                            <Badge className="bg-amber-950 text-amber-300">Needs secret</Badge>
                          )}
                        </div>
                        {wh.description && <div className="text-sm text-muted-foreground mt-0.5">{wh.description}</div>}
                        {!isOwner && isAdmin && (
                          <div className="text-xs text-muted-foreground mt-0.5">Owner: {wh.owner}</div>
                        )}
                      </div>
                    </Td>
                    <Td>
                      <div className="text-sm">{targetLabel(wh)}</div>
                    </Td>
                    <Td>
                      {status ? (
                        <div>
                          <Badge className={cn("text-[10px]", DELIVERY_BADGE[status] || "bg-zinc-800 text-zinc-300")}>
                            {status.toUpperCase()}
                          </Badge>
                          {last && <div className="text-xs text-muted-foreground mt-1">{formatTime(last.time)}</div>}
                          {last?.reason && status !== "started" && (
                            <div className="text-xs text-muted-foreground mt-0.5">{last.reason}</div>
                          )}
                        </div>
                      ) : (
                        <span className="text-muted-foreground text-sm">No deliveries</span>
                      )}
                    </Td>
                    <Td className="text-center">
                      <Checkbox
                        checked={wh.enabled}
                        onCheckedChange={() => handleToggle(wh)}
                        onClick={(e) => e.stopPropagation()}
                      />
                    </Td>
                    <Td>
                      <div className="flex items-center gap-1 justify-end">
                        {canEdit && (
                          <Button
                            variant="ghost"
                            size="sm"
                            className="h-7 w-7 p-0"
                            onClick={(e) => {
                              e.stopPropagation();
                              onNavigate({ type: "webhook-detail", id: wh.id });
                            }}
                            title="Edit"
                          >
                            <Pencil className="h-3.5 w-3.5" />
                          </Button>
                        )}
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <Button
                              variant="ghost"
                              size="sm"
                              className="h-7 w-7 p-0"
                              onClick={(e) => e.stopPropagation()}
                            >
                              <MoreVertical className="h-3.5 w-3.5" />
                            </Button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end">
                            {canEdit && (
                              <>
                                <DropdownMenuItem onClick={() => setRotateTarget(wh)}>
                                  <KeyRound className="h-3.5 w-3.5 mr-2" />
                                  Rotate secret
                                </DropdownMenuItem>
                                <DropdownMenuSeparator />
                              </>
                            )}
                            <DropdownMenuItem
                              className="text-destructive"
                              onClick={() => setDeleteTarget(wh)}
                            >
                              <Trash2 className="h-3.5 w-3.5 mr-2" />
                              Delete
                            </DropdownMenuItem>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      </div>
                    </Td>
                  </Tr>
                  {expandedId === wh.id && (
                    <Tr>
                      <Td colSpan={5} className="p-0">
                        <div className="px-4 py-3 bg-muted/20 border-y border-border">
                          <WebhookHistory webhook={wh} onNavigate={onNavigate} />
                        </div>
                      </Td>
                    </Tr>
                  )}
                </React.Fragment>
              );
            })}
          </Tbody>
        </Table>
      )}
    </div>
  );
}

function RotateSecretConfirmDialog({ target, onCancel, onRotate }) {
  const [mode, setMode] = useState("generate"); // "generate" | "paste"
  const [pasteValue, setPasteValue] = useState("");

  if (!target) return null;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60">
      <div className="bg-card border border-border rounded-xl p-6 w-full max-w-md shadow-xl">
        <h3 className="text-lg font-semibold mb-1">Rotate secret</h3>
        <p className="text-muted-foreground text-sm mb-4">
          Replace the secret for "{target.name}". The old secret will stop working immediately.
        </p>

        <div className="flex gap-2 mb-4">
          <Button
            variant={mode === "generate" ? "default" : "outline"}
            size="sm"
            onClick={() => setMode("generate")}
          >
            Generate new
          </Button>
          <Button
            variant={mode === "paste" ? "default" : "outline"}
            size="sm"
            onClick={() => setMode("paste")}
          >
            Paste secret
          </Button>
        </div>

        {mode === "paste" && (
          <div className="mb-4">
            <input
              type="password"
              className="w-full bg-background border border-border rounded-lg px-3 py-2 text-sm"
              placeholder="Paste the new secret…"
              value={pasteValue}
              onChange={(e) => setPasteValue(e.target.value)}
            />
          </div>
        )}

        <div className="flex gap-2 justify-end">
          <Button variant="outline" onClick={onCancel}>Cancel</Button>
          <Button
            onClick={() => onRotate(mode === "generate", pasteValue)}
            disabled={mode === "paste" && !pasteValue}
          >
            Rotate
          </Button>
        </div>
      </div>
    </div>
  );
}
