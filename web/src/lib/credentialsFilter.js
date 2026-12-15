// Filter credentials by access scope (all / shared / personal) and persist
// the user's choice in localStorage.  Modelled on sidebarPreference.js
// (per-user key, testable storage param) and tagFilter.js (filter function).

import { effectiveOwner } from "./owner.js";

const VALID_FILTERS = ["all", "shared", "personal"];
const VALID_KINDS = ["all", "ssh", "env", "file", "registry"];

// Base key; the full key is "<base>.<subject>" so different users don't
// collide.  subject is the effectiveOwner-normalized value (e.g. "local:alice",
// "jwt:issuer#sub", or "none:").
export function credentialFilterKey(subject) {
  return `agenthive.credentials.accessFilter.${effectiveOwner(subject)}`;
}

// Return the stored access filter value ("all" | "shared" | "personal") for
// the given user subject, defaulting to "all".  Accepts an optional storage
// object for testing.
export function readCredentialFilter(subject, storage = globalThis.localStorage) {
  try {
    const value = storage?.getItem(credentialFilterKey(subject));
    if (value && VALID_FILTERS.includes(value)) return value;
  } catch {
    // Storage may be unavailable (private browsing mode).
  }
  return "all";
}

// Persist the access filter choice for the given user subject.  Silently
// ignores invalid values and storage errors.
export function writeCredentialFilter(subject, filter, storage = globalThis.localStorage) {
  if (!VALID_FILTERS.includes(filter)) return;
  try {
    storage?.setItem(credentialFilterKey(subject), filter);
  } catch {
    // Storage may be unavailable (private browsing mode).
  }
}

export function credentialKindFilterKey(subject) {
  return `agenthive.credentials.kindFilter.${effectiveOwner(subject)}`;
}

export function readCredentialKindFilter(subject, storage = globalThis.localStorage) {
  try {
    const value = storage?.getItem(credentialKindFilterKey(subject));
    if (value && VALID_KINDS.includes(value)) return value;
  } catch {
    // Storage may be unavailable.
  }
  return "all";
}

export function writeCredentialKindFilter(subject, filter, storage = globalThis.localStorage) {
  if (!VALID_KINDS.includes(filter)) return;
  try {
    storage?.setItem(credentialKindFilterKey(subject), filter);
  } catch {
    // Storage may be unavailable.
  }
}

// Filter an array of credential objects by access scope.  "shared" keeps
// only credentials where shared === true.  "personal" keeps only credentials
// where shared !== true (including credentials owned by other users that an
// admin can see).  "all" returns the full list unchanged.
export function filterCredentials(creds, accessFilter) {
  if (accessFilter === "all" || !VALID_FILTERS.includes(accessFilter)) {
    return creds;
  }
  const wantShared = accessFilter === "shared";
  return creds.filter((c) => Boolean(c.shared) === wantShared);
}

export function filterCredentialsByKind(creds, kindFilter) {
  if (kindFilter === "all" || !VALID_KINDS.includes(kindFilter)) return creds;
  return creds.filter((credential) => credential.kind === kindFilter);
}

export function filterCredentialsByAccessAndKind(creds, accessFilter, kindFilter) {
  return filterCredentialsByKind(filterCredentials(creds, accessFilter), kindFilter);
}
