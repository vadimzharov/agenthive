import React, { useState } from "react";
import * as Popover from "@radix-ui/react-popover";
import { ExternalLink, KeyRound, Check, Copy, Plug, PlugZap } from "lucide-react";
import { Button } from "./ui/button";
import { connectionItems, connectionsDisabledReason } from "../lib/connections.js";
import { passwordFor } from "../lib/surfaceAuth.js";
import { api } from "../lib/api.js";
import { cn } from "../lib/utils.js";

export function ConnectionsButton({ inst }) {
  const items = connectionItems(inst);
  const disabled = connectionsDisabledReason(inst);
  if (disabled) {
    return (
      <Button
        variant="ghost"
        size="icon"
        disabled
        title={disabled}
        aria-label={`Connections: ${disabled}`}
      >
        <PlugZap className="h-4 w-4" />
      </Button>
    );
  }

  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        <Button
          variant="ghost"
          size="icon"
          title="Connections"
          aria-label="Connections"
        >
          <Plug className="h-4 w-4" />
        </Button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          className="z-50 min-w-[16rem] rounded-md border border-border bg-card p-2 shadow-md"
          sideOffset={4}
          align="start"
        >
          <div className="text-xs font-medium text-muted-foreground mb-1.5">Connections</div>
          <div className="space-y-1">
            {items.map((item) => (
              <ConnectionRow key={`${item.name}`} item={item} inst={inst} />
            ))}
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

function ConnectionRow({ item, inst }) {
  const [copied, setCopied] = useState(false);
  const [copying, setCopying] = useState(false);
  const [copyError, setCopyError] = useState("");

  async function handleCopyPassword() {
    if (!item.passwordKey) return;
    setCopyError("");
    setCopying(true);
    try {
      const pw = await api.getInstancePasswords(inst.spec.id);
      await navigator.clipboard.writeText(passwordFor(pw, item.passwordKey));
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      setCopyError(err.message);
    } finally {
      setCopying(false);
    }
  }

  const usernameHint = item.username ? ` (user: ${item.username})` : "";

  return (
    <div className="flex items-center justify-between gap-1">
      <span className="text-xs truncate" title={item.name}>{item.name}</span>
      <div className="flex items-center gap-0.5 shrink-0">
        <a
          href={item.url}
          target="_blank"
          rel="noopener"
          className={cn(
            "inline-flex h-6 w-6 items-center justify-center rounded text-muted-foreground hover:bg-muted hover:text-foreground",
            "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50"
          )}
          title={`Open ${item.name}${usernameHint}`}
          aria-label={`Open ${item.name}${usernameHint}`}
        >
          <ExternalLink className="h-3 w-3" />
        </a>
        <button
          type="button"
          className={cn(
            "inline-flex h-6 w-6 items-center justify-center rounded text-muted-foreground hover:bg-muted hover:text-foreground",
            "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50",
            copyError && "text-destructive"
          )}
          title={`Copy ${item.name} URL`}
          aria-label={`Copy ${item.name} URL`}
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(item.url);
              // Brief visual feedback on the copy URL button
            } catch { /* noop */ }
          }}
        >
          <Copy className="h-3 w-3" />
        </button>
        {item.passwordKey && (
          <button
            type="button"
            className={cn(
              "inline-flex h-6 w-6 items-center justify-center rounded text-muted-foreground hover:bg-muted hover:text-foreground",
              "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50",
              copyError && "text-destructive"
            )}
            title={`Copy ${item.name} password${usernameHint}`}
            aria-label={`Copy ${item.name} password${usernameHint}`}
            onClick={handleCopyPassword}
            disabled={!!copying}
          >
            {copied
              ? <Check className="h-3 w-3 text-emerald-400" />
              : copying
                ? <span className="text-[9px]">…</span>
                : <KeyRound className="h-3 w-3" />
            }
          </button>
        )}
      </div>
      {copyError && <span className="text-[10px] text-destructive">{copyError}</span>}
    </div>
  );
}
