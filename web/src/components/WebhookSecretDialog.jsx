import React, { useState } from "react";
import { Copy, Eye, EyeOff, X } from "lucide-react";
import { Button } from "./ui/button";
import { cn } from "../lib/utils";

export function WebhookSecretDialog({ secret, onClose, webhookId }) {
  const [copied, setCopied] = useState(false);
  const [visible, setVisible] = useState(false);

  if (!secret) return null;

  const handleCopy = () => {
    navigator.clipboard.writeText(secret);
    setCopied(true);
    setTimeout(() => setCopied(false), 2000);
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60">
      <div className="bg-card border border-border rounded-xl p-6 w-full max-w-lg shadow-xl">
        <div className="flex items-center justify-between mb-4">
          <h3 className="text-lg font-semibold">Webhook URL & Secret</h3>
          <button onClick={onClose} className="text-muted-foreground hover:text-foreground">
            <X className="h-5 w-5" />
          </button>
        </div>

        <div className="space-y-4">
          <div>
            <label className="text-sm font-medium text-muted-foreground mb-1 block">Webhook URL</label>
            <div className="flex gap-2">
              <code className="flex-1 bg-muted/50 border border-border rounded-lg px-3 py-2 text-sm font-mono overflow-x-auto">
                {window.location.origin}/hooks/{webhookId}
              </code>
              <Button variant="outline" size="sm" onClick={() => {
                navigator.clipboard.writeText(`${window.location.origin}/hooks/${webhookId}`);
              }}>
                <Copy className="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>

          <div>
            <label className="text-sm font-medium text-muted-foreground mb-1 block">Secret</label>
            <div className="flex gap-2">
              <code className={cn(
                "flex-1 bg-muted/50 border border-border rounded-lg px-3 py-2 text-sm font-mono overflow-x-auto",
                !visible && "blur-sm"
              )}>
                {secret}
              </code>
              <Button variant="outline" size="sm" onClick={() => setVisible(!visible)}>
                {visible ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
              </Button>
              <Button variant="outline" size="sm" onClick={handleCopy}>
                {copied ? "Copied" : <Copy className="h-3.5 w-3.5" />}
              </Button>
            </div>
            <p className="text-xs text-muted-foreground mt-1.5">
              This secret won't be shown again. Use <strong>Rotate secret</strong> to change it.
            </p>
          </div>
        </div>

        <div className="flex justify-end mt-6">
          <Button onClick={onClose}>Done</Button>
        </div>
      </div>
    </div>
  );
}
