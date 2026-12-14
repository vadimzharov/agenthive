/** Return true when the auth mode has a user-management UI (Users page, API keys page). */
export function modeHasUsers(authMode) {
  return authMode === "local" || authMode === "proxy" || authMode === "oidc";
}
