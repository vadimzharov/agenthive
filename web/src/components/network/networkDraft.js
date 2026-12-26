export const EMPTY_NETWORK_PEERS = [];

export function networkPreviewKey({ mode, ingressFrom, agentEgress, attach }) {
  return JSON.stringify({ mode, ingressFrom, agentEgress, ...(attach && Object.keys(attach).length ? { attach } : {}) });
}

export function mergeAttachDraft(presets, current, nameOf) {
  return Object.fromEntries(presets.map((preset) => {
    const name = nameOf(preset);
    return [name, current[name] || preset.spec?.attach || "optional"];
  }));
}

export function networkDraftChanged(network, draft, presets, nameOf) {
  if (!network) return false;
  return draft.mode !== network.mode
    || JSON.stringify(draft.ingressFrom) !== JSON.stringify(network.ingressFrom || EMPTY_NETWORK_PEERS)
    || draft.agentEgress !== (network.agentEgress || "open")
    || presets.some((preset) => (draft.attach[nameOf(preset)] || preset.spec?.attach || "optional") !== (preset.spec?.attach || "optional"));
}

export function canReviewNetworkDraft({ changed, previewCurrent, previewLoading, previewError, invalid }) {
  return !!changed && !!previewCurrent && !previewLoading && !previewError && !invalid;
}

export function networkSaveResultText(parts = {}) {
  return Object.entries(parts).map(([name, part]) => `${name}: ${part.status}${part.error ? ` — ${part.error}` : ""}`).join(". ");
}

export function lineSelectionKey(side, id) { return `${side}:${id}`; }

export function selectedDiagramLine(lines, key, inboundLines) {
  const [side, ...idParts] = key.split(":");
  const id = idParts.join(":");
  return lines.find((line) => line.id === id && (line.side || (inboundLines.includes(line) ? "in" : "out")) === side);
}
