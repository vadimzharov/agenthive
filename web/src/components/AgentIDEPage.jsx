import React from "react";
import { canEmbedIDE, ideEmbeddingReason, ideSurface } from "../lib/ideEmbedding.js";
import { DOCS } from "../lib/docsLinks.js";
import { Button } from "./ui/button";

export function AgentIDEPage({ instance, reloadKey = 0, active = true, frameEnabled = false, authMode = "", sessionError = "", onEdit = null }) {
  const surface = ideSurface(instance);
  const embeddable = canEmbedIDE(instance, window.location.origin, authMode);
  if (!embeddable) {
    if (!active) return null;
    return (
      <div className="max-w-xl mx-auto px-6 py-8">
        <p className="text-sm text-muted-foreground">{ideEmbeddingReason(instance, window.location.origin, authMode, sessionError)}</p>
        <div className="mt-4 flex flex-wrap items-center gap-4 text-sm">
          <a className="text-primary underline-offset-4 hover:underline" href={DOCS.externalUrlsSignIn}>External URL setup</a>
          {onEdit && <Button variant="secondary" size="sm" onClick={onEdit}>Edit</Button>}
        </div>
      </div>
    );
  }
  if (!frameEnabled) {
    if (!active) return null;
    if (sessionError) return (
      <div className="max-w-xl mx-auto px-6 py-8">
        <p className="text-sm text-muted-foreground">{ideEmbeddingReason(instance, window.location.origin, authMode, sessionError)}</p>
        <div className="mt-4 flex flex-wrap items-center gap-4 text-sm">
          <a className="text-primary underline-offset-4 hover:underline" href={DOCS.externalUrlsSignIn}>External URL setup</a>
          {onEdit && <Button variant="secondary" size="sm" onClick={onEdit}>Edit</Button>}
        </div>
      </div>
    );
    return <p className="px-6 py-8 text-sm text-muted-foreground">Checking AgentHive sign-in…</p>;
  }

  return (
    <iframe
      key={`${instance.spec.id}-${reloadKey}`}
      src={surface.url}
      title={`${instance.spec.name} IDE`}
      allow="clipboard-read; clipboard-write; fullscreen"
      aria-hidden={!active}
      inert={active ? undefined : ""}
      className={`h-full w-full border-0 ${active ? "" : "hidden"}`}
    />
  );
}
