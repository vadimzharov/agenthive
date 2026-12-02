export const MAX_UPLOAD_BYTES = 50 * 1024 * 1024;

export function uploadError(status, message = "") {
  if (status === 413) return "File too large: the limit is 50 MiB, or less if this AgentHive's ingress sets a lower body-size limit.";
  if (status === 409) return "Update the agent to enable uploads to /uploads.";
  if (status === 507 || /no space left on device/i.test(message)) return "The instance's Data volume is full.";
  if (status === 400) return message || "The agent is not running.";
  if (status === 404) return "This instance was not found or you do not own it.";
  return message || `Upload failed${status ? ` (${status})` : ""}.`;
}

function uploadOne(id, file, onProgress, signal) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    const abort = () => xhr.abort();
    signal?.addEventListener("abort", abort, { once: true });
    xhr.open("POST", `/api/instances/${encodeURIComponent(id)}/files?name=${encodeURIComponent(file.name || "pasted-image.png")}`);
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.upload.onprogress = (event) => onProgress?.(event.lengthComputable ? event.loaded / event.total : 0);
    xhr.onload = () => {
      let body = {};
      try { body = JSON.parse(xhr.responseText || "{}"); } catch { /* use status message */ }
      signal?.removeEventListener("abort", abort);
      if (xhr.status >= 200 && xhr.status < 300) resolve(body);
      else reject(new Error(uploadError(xhr.status, body.error)));
    };
    xhr.onerror = () => { signal?.removeEventListener("abort", abort); reject(new Error("Upload connection failed.")); };
    xhr.onabort = () => { signal?.removeEventListener("abort", abort); reject(new DOMException("Upload cancelled", "AbortError")); };
    xhr.send(file);
  });
}

export async function uploadFiles(id, files, onProgress, { signal } = {}) {
  const list = Array.from(files || []);
  if (list.length > 10) throw new Error("Upload at most 10 files at a time.");
  const oversized = list.find((file) => file instanceof File && file.size > MAX_UPLOAD_BYTES);
  if (oversized) throw new Error(`${oversized.name || "File"} exceeds the 50 MiB limit.`);
  const results = [];
  for (let i = 0; i < list.length; i += 1) {
    const file = list[i];
    if (!(file instanceof File)) continue;
    if (file.size > MAX_UPLOAD_BYTES) throw new Error(`${file.name || "File"} exceeds the 50 MiB limit.`);
    if (signal?.aborted) throw new DOMException("Upload cancelled", "AbortError");
    results.push(await uploadOne(id, file, (fraction) => onProgress?.({ index: i, count: list.length, fraction, file }), signal));
  }
  return results;
}
