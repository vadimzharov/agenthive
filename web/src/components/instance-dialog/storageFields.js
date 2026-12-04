import { compareKubernetesQuantities } from "../../lib/kubernetesQuantity.js";

export function storageShrinkError(value, currentRequest) {
  if (!value || !currentRequest) return "";
  return compareKubernetesQuantities(value, currentRequest) < 0
    ? `Volumes can only grow; current size is ${currentRequest}`
    : "";
}

export function storageCurrentText(volume) {
  if (!volume) return "";
  if (volume.resizePending) return "Resize finishes on restart";
  if (volume.capacity && volume.requestedSize && volume.capacity !== volume.requestedSize) {
    return `Current: ${volume.capacity} · Requested: ${volume.requestedSize}`;
  }
  return volume.capacity ? `Current: ${volume.capacity}` : "";
}
