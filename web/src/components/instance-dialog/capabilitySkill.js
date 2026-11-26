import { useCallback, useRef } from "react";

/* Load a single capability's skill on click and cache the result for the
   lifetime of the dialog instance (one dialogRef).  The caller holds a
   `useRef(new Map())` and passes it here so repeated clicks on the same
   capability don't re-fetch.

   Returns { name, body, error } where:
   - body is the effective skill content (skill.content from GET /api/capabilities/{id})
   - error is set when content is empty or the request fails (failures are NOT
     cached so a retry can work)
*/

export function loadCapabilitySkill(id, cache, fetcher) {
  const cached = cache.get(id);
  if (cached) return cached;

  const loading = { name: null, body: null, error: null, loading: true };
  cache.set(id, loading);

  fetcher(id).then((cap) => {
    const content = cap?.skill?.content;
    const name = cap?.displayName || cap?.name || id;
    const result = content != null && content !== ""
      ? { name, body: content, error: null, loading: false }
      : { name, body: null, error: "This capability's skill has no content.", loading: false };
    cache.set(id, result);
    return result;
  }).catch((err) => {
    const msg = err?.message || "unknown error";
    // Do NOT cache the error — leave the loading entry so the next call retries.
    cache.delete(id);
    // Still return something so the caller can show the error once.
    return { name: null, body: null, error: `Couldn't load the skill: ${msg}`, loading: false };
  });

  return loading;
}

/**
 * Hook that creates a stable Map ref and a memoised load function.
 * Usage in InstanceDialog:
 *   const { loadSkill, cache } = useCapabilitySkillCache(api.getCapability);
 *   // on View click:
 *   const skill = loadSkill(capabilityId);
 */
export function useCapabilitySkillCache(fetcher) {
  const cache = useRef(new Map());

  const loadSkill = useCallback((id) => {
    return loadCapabilitySkill(id, cache.current, fetcher);
  }, [fetcher]);

  return { loadSkill, cache };
}
