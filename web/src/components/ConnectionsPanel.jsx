import React, { useState, useEffect } from "react";
import * as Popover from "@radix-ui/react-popover";
import { ExternalLink, KeyRound, Check, Copy, Plug, PlugZap } from "lucide-react";
import { Button } from "./ui/button";
import { connectionItems, connectionsDisabledReason } from "../lib/connections.js";
import { passwordFor } from "../lib/surfaceAuth.js";
import { api } from "../lib/api.js";
import { cn } from "../lib/utils.js";

let capabilityCatalogPromise;
let capabilityCatalogCache;
function loadCapabilityCatalog() {
  if (capabilityCatalogCache) return Promise.resolve(capabilityCatalogCache);
  if (!capabilityCatalogPromise) {
    capabilityCatalogPromise = api.getCapabilities()
      .then((list) => { capabilityCatalogCache = list || []; return capabilityCatalogCache; })
      .catch(() => { capabilityCatalogPromise = null; return []; });
  }
  return capabilityCatalogPromise;
}

// labelClassName styles the "Connections" text, e.g. to hide it on narrow
// headers; the button keeps its title and aria-label.
export function ConnectionsButton({ inst, labelClassName }) {
  const [catalog, setCatalog] = useState([]);
  useEffect(() => { loadCapabilityCatalog().then(setCatalog); }, []);
  const items = connectionItems(inst);
  const disabled = connectionsDisabledReason(inst, catalog);
  if (disabled) {
    return (
      <Button
        variant="ghost"
        size="sm"
        disabled
        title={disabled}
        aria-label={`Connections: ${disabled}`}
        className="whitespace-nowrap"
      >
        <PlugZap className="h-3.5 w-3.5 shrink-0" /> <span className={labelClassName}>Connections</span>
      </Button>
    );
  }

  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        <Button
          variant="ghost"
          size="sm"
          title="Connections"
          aria-label="Connections"
          className="whitespace-nowrap"
        >
          <Plug className="h-3.5 w-3.5 shrink-0" /> <span className={labelClassName}>Connections</span>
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
  const [urlCopied, setUrlCopied] = useState(false);
  const [urlError, setUrlError] = useState("");
  const [pwCopied, setPwCopied] = useState(false);
  const [pwCopying, setPwCopying] = useState(false);
  const [pwError, setPwError] = useState("");

  async function handleCopyUrl() {
    setUrlError("");
    try {
      await navigator.clipboard.writeText(item.url);
      setUrlCopied(true);
      setTimeout(() => setUrlCopied(false), 2000);
    } catch {
      setUrlError("Copy failed");
    }
  }

  async function handleCopyPassword() {
    if (!item.passwordKey) return;
    setPwError("");
    setPwCopying(true);
    try {
      const pw = await api.getInstancePasswords(inst.spec.id);
      await navigator.clipboard.writeText(passwordFor(pw, item.passwordKey));
      setPwCopied(true);
      setTimeout(() => setPwCopied(false), 2000);
    } catch (err) {
      setPwError(err.message);
    } finally {
      setPwCopying(false);
    }
  }

  const usernameHint = item.username ? ` (user: ${item.username})` : "";

  return (
    <div className="flex items-center justify-between gap-1">
      <span className="text-xs truncate" title={item.name}>{item.name}</span>
      <div className="flex items-center gap-0.5 shrink-0">
        {item.signIn && <span className="mr-1 text-xs text-muted-foreground">Sign in with AgentHive</span>}
        <a
          href={item.url}
          target="_blank"
          rel="noopener"
          className={cn(
            "inline-flex items-center gap-0.5 rounded px-1 py-0.5 text-xs text-muted-foreground hover:bg-muted hover:text-foreground",
            "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50"
          )}
          title={`Open ${item.name}${usernameHint}`}
          aria-label={`Open ${item.name}${usernameHint}`}
        >
          <ExternalLink className="h-3 w-3" /> Open
        </a>
        <button
          type="button"
          className={cn(
            "inline-flex items-center gap-0.5 rounded px-1 py-0.5 text-xs text-muted-foreground hover:bg-muted hover:text-foreground",
            "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50",
            urlError && "text-destructive"
          )}
          title={`Copy ${item.name} URL`}
          aria-label={`Copy ${item.name} URL`}
          onClick={handleCopyUrl}
        >
          {urlCopied
            ? <Check className="h-3 w-3 text-emerald-400" />
            : <Copy className="h-3 w-3" />
          }
          URL
        </button>
        {item.passwordKey && (
          <button
            type="button"
            className={cn(
              "inline-flex items-center gap-0.5 rounded px-1 py-0.5 text-xs text-muted-foreground hover:bg-muted hover:text-foreground",
              "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50",
              pwError && "text-destructive"
            )}
            title={`Copy ${item.name} password${usernameHint}`}
            aria-label={`Copy ${item.name} password${usernameHint}`}
            onClick={handleCopyPassword}
            disabled={!!pwCopying}
          >
            {pwCopied
              ? <Check className="h-3 w-3 text-emerald-400" />
              : pwCopying
                ? <span className="text-[9px]">…</span>
                : <KeyRound className="h-3 w-3" />
            }
            Password
          </button>
        )}
      </div>
      {(urlError || pwError) && <span className="text-[10px] text-destructive">{urlError || pwError}</span>}
    </div>
  );
}
