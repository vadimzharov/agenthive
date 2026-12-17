export function formatBackupBytes(value) {
  if (!Number.isFinite(value) || value < 0) return "Unknown";
  if (value < 1024 ** 2) return `${Math.round(value / 1024)} KiB`;
  const unit = value < 1024 ** 3 ? "MiB" : "GiB";
  return `${(value / (unit === "MiB" ? 1024 ** 2 : 1024 ** 3)).toFixed(1)} ${unit}`;
}

export function restoreMultipart(file, options) {
  const body = new FormData();
  body.append("options", new Blob([JSON.stringify(options)], { type: "application/json" }));
  body.append("file", file, file.name);
  return body;
}

export function uploadAgentRestore(url, file, options, onProgress) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", url);
    xhr.setRequestHeader("X-AgentHive-Upload", "1");
    xhr.upload.onprogress = (event) => onProgress?.(event.lengthComputable ? event.loaded / event.total : 0);
    xhr.onload = () => {
      let payload = {};
      try { payload = JSON.parse(xhr.responseText || "{}"); } catch { /* use status text */ }
      if (xhr.status >= 200 && xhr.status < 300) resolve(payload);
      else {
        const error = new Error(payload.error || (xhr.status === 413 ? "Upload was too large for the ingress. Ask an administrator to check the ingress settings." : `Restore failed (${xhr.status || "connection lost"}).`));
        error.status = xhr.status;
        reject(error);
      }
    };
    xhr.onerror = () => reject(new Error("Upload stopped because the connection was lost. Check the ingress upload limit, then try again."));
    xhr.send(restoreMultipart(file, options));
  });
}

export async function previewAgentRollback(id, file, options) {
  const body = new FormData();
  body.append("options", new Blob([JSON.stringify(options)], { type: "application/json" }));
  body.append("file", file.slice(0, 1024 * 1024), file.name);
  const response = await fetch(`/api/instances/${encodeURIComponent(id)}/restore/preview`, {
    method: "POST", headers: { "X-AgentHive-Upload": "1" }, body,
  });
  const payload = await response.json().catch(() => ({}));
  if (!response.ok) {
    const error = new Error(payload.error || `Restore preview failed (${response.status}).`);
    error.status = response.status;
    throw error;
  }
  return payload;
}

export function uploadAgentRollback(id, file, options, onProgress) {
  return uploadAgentRestore(`/api/instances/${encodeURIComponent(id)}/restore`, file, options, onProgress);
}

export function rollbackDefaults(mode) {
  return { restoreSettings: mode === "rollback" };
}
