export function uploadError(status, message = "") {
  if (status === 413) return message || "File too large for this AgentHive or its ingress body-size limit.";
  if (status === 409) return "Update the agent to enable uploads to /uploads.";
  if (status === 507 || /no space left on device/i.test(message)) return message || "The destination volume is full.";
  if (status === 400) return message || "The agent is not running.";
  if (status === 404) return "This instance was not found or you do not own it.";
  return message || `Upload failed${status ? ` (${status})` : ""}.`;
}

let cachedMaxBytes;
export async function getMaxUploadBytes() {
  if (Number.isFinite(cachedMaxBytes)) return cachedMaxBytes;
  const response = await fetch("/api/version");
  if (!response.ok) throw new Error("Could not read the upload size limit.");
  const data = await response.json();
  if (!Number.isFinite(data.maxUploadBytes) || data.maxUploadBytes <= 0) throw new Error("AgentHive did not report an upload size limit.");
  cachedMaxBytes = data.maxUploadBytes;
  return cachedMaxBytes;
}

function uploadOne(id, file, onProgress, { signal, dest, subpath, overwrite } = {}) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    const abort = () => xhr.abort();
    signal?.addEventListener("abort", abort, { once: true });
    const query = new URLSearchParams({ name: file.name || "pasted-image.png" });
    if (dest) query.set("dest", dest);
    if (subpath) query.set("subpath", subpath);
    if (overwrite) query.set("overwrite", "true");
    xhr.open("POST", `/api/instances/${encodeURIComponent(id)}/files?${query}`);
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.upload.onprogress = (event) => onProgress?.(event.lengthComputable ? event.loaded / event.total : 0);
    xhr.onload = () => {
      let body = {};
      try { body = JSON.parse(xhr.responseText || "{}"); } catch { /* use status message */ }
      signal?.removeEventListener("abort", abort);
      if (xhr.status >= 200 && xhr.status < 300) resolve(body);
      else { const error = new Error(uploadError(xhr.status, body.error)); error.status = xhr.status; error.path = body.path; error.exists = body.exists === true; reject(error); }
    };
    xhr.onerror = () => { signal?.removeEventListener("abort", abort); reject(new Error("Upload connection failed.")); };
    xhr.onabort = () => { signal?.removeEventListener("abort", abort); reject(new DOMException("Upload cancelled", "AbortError")); };
    xhr.send(file);
  });
}

export async function uploadFiles(id, files, onProgress, options = {}) {
  const { signal, dest, subpath, overwrite } = options;
  const maxBytes = Number.isFinite(options.maxBytes) ? options.maxBytes : await getMaxUploadBytes();
  const list = Array.from(files || []);
  if (list.length > 10) throw new Error("Upload at most 10 files at a time.");
  const oversized = list.find((file) => file instanceof File && Number.isFinite(maxBytes) && file.size > maxBytes);
  if (oversized) throw new Error(`${oversized.name || "File"} exceeds this AgentHive's upload limit.`);
  const results = [];
  for (let i = 0; i < list.length; i += 1) {
    const file = list[i];
    if (!(file instanceof File)) continue;
    if (Number.isFinite(maxBytes) && file.size > maxBytes) throw new Error(`${file.name || "File"} exceeds this AgentHive's upload limit.`);
    if (signal?.aborted) throw new DOMException("Upload cancelled", "AbortError");
    results.push(await uploadOne(id, file, (fraction) => onProgress?.({ index: i, count: list.length, fraction, file }), { signal, dest, subpath, overwrite }));
  }
  return results;
}
