export const EMPTY_NETWORK_PEERS = [];

export function networkPreviewKey({ mode, ingressFrom, agentEgress, attach, egressProxyMode }) {
  return JSON.stringify({ mode, ingressFrom, agentEgress, egressProxyMode, ...(attach && Object.keys(attach).length ? { attach } : {}) });
}

// Every preset's Attach mode, with the unsaved changes applied.
export function attachWithEdits(presets, edits, nameOf) {
  return Object.fromEntries(presets.map((preset) => [nameOf(preset), edits[nameOf(preset)] || preset.spec?.attach || "optional"]));
}

export function networkDraftChanged(network, draft, presets, nameOf) {
  if (!network) return false;
  return draft.mode !== network.mode
    || JSON.stringify(draft.ingressFrom) !== JSON.stringify(network.ingressFrom || EMPTY_NETWORK_PEERS)
    || draft.agentEgress !== (network.agentEgress || "open")
    || (draft.egressProxyMode || "off") !== (network.egressProxyMode || "off")
    || presets.some((preset) => (draft.attach[nameOf(preset)] || preset.spec?.attach || "optional") !== (preset.spec?.attach || "optional"));
}

export function canReviewNetworkDraft({ changed, previewCurrent, previewLoading, previewError, invalid }) {
  return !!changed && !!previewCurrent && !previewLoading && !previewError && !invalid;
}

const PART_NAMES = { network: "Ingress and egress" };
const partName = (name) => PART_NAMES[name] || name.replace(/^(attach|preset)[.:/]/, "Attach mode of ");

export function networkSaveResultText(parts = {}) {
  return Object.entries(parts).filter(([, part]) => part.status !== "saved")
    .map(([name, part]) => `${partName(name)}: ${part.error || "not saved"}`).join(". ");
}

export function networkReviewItems({ network, draft, presets, nameOf }) {
  const items = [];
  const label = { open: "Open", restricted: "Restricted", "restricted-cilium": "Restricted with Cilium", required: "Required", default: "Default", optional: "Optional", off: "Off" };
  const add = (name, from, to) => { if (from !== to) items.push(`${name}: ${label[from] || from} → ${label[to] || to}`); };
  add("Ingress", network.mode || "open", draft.mode);
  const before = network.ingressFrom || EMPTY_NETWORK_PEERS;
  if (JSON.stringify(before) !== JSON.stringify(draft.ingressFrom)) items.push(`Ingress peers: ${before.length} → ${draft.ingressFrom.length}${before.length === draft.ingressFrom.length ? " (changed)" : ""}`);
  add("Agent egress", network.agentEgress || "open", draft.agentEgress);
  add("Egress proxy", network.egressProxyMode || "off", draft.egressProxyMode || "off");
  for (const preset of presets) add(`Attach mode of ${preset.spec?.displayName || nameOf(preset)}`, preset.spec?.attach || "optional", draft.attach[nameOf(preset)]);
  return items;
}
