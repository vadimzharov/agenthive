// Unsaved edits on the Settings page (#1195). Each card reports whether it
// has unsaved edits; the page asks before switching group, leaving the page
// or closing the tab while any card is dirty, and the sub-navigation marks
// the groups that have one.

// sameSettingValue compares two form values by content. Settings values are
// plain JSON (strings, numbers, booleans, arrays and objects), so their JSON
// form is a fair comparison; key order comes from the same code path on both
// sides.
export function sameSettingValue(a, b) {
  return JSON.stringify(a) === JSON.stringify(b);
}

export function createDirtyRegistry() {
  const dirtyCards = new Map(); // card id -> group id
  const listeners = new Set();
  const notify = () => listeners.forEach((fn) => fn());
  return {
    set(id, group, dirty) {
      const was = dirtyCards.has(id);
      if (dirty) dirtyCards.set(id, group);
      else dirtyCards.delete(id);
      if (was !== !!dirty) notify();
    },
    isDirty(group) {
      if (group == null) return dirtyCards.size > 0;
      for (const g of dirtyCards.values()) if (g === group) return true;
      return false;
    },
    dirtyGroups() {
      return new Set(dirtyCards.values());
    },
    subscribe(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
  };
}

export const UNSAVED_MESSAGE = "You have unsaved changes on this page. Leave without saving?";
