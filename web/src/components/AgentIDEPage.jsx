import React from "react";
import { canEmbedIDE, ideSurface } from "../lib/ideEmbedding.js";

export function AgentIDEPage({ instance, reloadKey = 0, active = true }) {
  const surface = ideSurface(instance);
  if (!canEmbedIDE(instance)) return null;

  return (
    <iframe
      key={`${instance.spec.id}-${reloadKey}`}
      src={surface.url}
      title={`${instance.spec.name} IDE`}
      allow="clipboard-read; clipboard-write; fullscreen"
      aria-hidden={!active}
      inert={!active}
      className={`h-full w-full border-0 ${active ? "" : "hidden"}`}
    />
  );
}
