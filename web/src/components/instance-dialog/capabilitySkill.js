// The skill a capability brings, loaded when its View button is clicked
// (issue #352). GET /api/capabilities strips skill.content, so the dialog
// fetches GET /api/capabilities/{id} per capability, on demand.
//
// `cache` is a Map kept for the dialog's lifetime: it holds the promise of a
// successful load, so two clicks (even concurrent ones) fetch once. A failed
// load is removed again, so the next click retries.

export function loadCapabilitySkill(id, cache, fetcher) {
  if (cache.has(id)) return cache.get(id);
  const promise = Promise.resolve()
    .then(() => fetcher(id))
    .then((cap) => {
      const body = cap?.skill?.content || "";
      return body
        ? { name: cap?.skill?.name || id, body, error: "" }
        : { name: cap?.skill?.name || id, body: "", error: "This capability's skill has no content." };
    })
    .catch((err) => {
      cache.delete(id);
      return { name: id, body: "", error: `Couldn't load the skill: ${err?.message || "request failed"}` };
    });
  cache.set(id, promise);
  return promise;
}
