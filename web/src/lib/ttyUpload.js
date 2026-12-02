// Handles the small upload protocol exposed by the sandboxed ttyd iframe.
// Keep this separate from React so source and payload validation stay easy
// to exercise in unit tests.
export function createTTYUploadMessageHandler({ source, instanceId, isFile, uploadFiles, postInsert, onDrag }) {
  return async (event) => {
    if (event.source !== source) return;
    const message = event.data;
    if (!message || typeof message !== "object") return;
    if (message.type === "ah-drag") {
      onDrag?.(Boolean(message.active), Number(message.count) || 0);
      return;
    }
    if (message.type !== "ah-files" || !Array.isArray(message.files)) return;
    const files = message.files.filter(isFile);
    if (!files.length) return;
    try {
      const uploaded = await uploadFiles(instanceId, files);
      if (uploaded.length) postInsert(`${uploaded.map((item) => item.path).join(" ")} `);
    } catch {
      // AgentPage owns the shared upload strip and reports errors there.
    }
  };
}
