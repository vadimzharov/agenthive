export function signInPageType(authMode, sessionExpired, viewType) {
  if (!sessionExpired && viewType !== "login") return null;
  if (sessionExpired && authMode === null) return "loading";
  if (authMode === "oidc") return "oidc";
  if (authMode === "local" || viewType === "login") return "local";
  return sessionExpired ? "expired" : "local";
}

// Keep auth config interpretation in this module so older servers (which do
// not send localEnabled) retain their single-method sign-in page.
export function signInOptions(authConfig, sessionExpired, viewType) {
  const mode = authConfig?.mode ?? null;
  const type = signInPageType(mode, sessionExpired, viewType);
  if (type === "oidc") {
    const local = mode === "oidc" && authConfig?.localEnabled === true;
    return { type, showOIDC: true, showLocal: local };
  }
  return { type, showOIDC: false, showLocal: type === "local" };
}

export function logoutRedirect(result) {
  return typeof result?.logoutURL === "string" && result.logoutURL ? result.logoutURL : null;
}

export function oidcReturnPath(location) {
  const params = new URLSearchParams(location.search || "");
  params.delete("signin_error");
  const search = params.toString();
  return `${location.pathname || "/"}${search ? `?${search}` : ""}`;
}

export function oidcLoginURL(location) {
  return `/api/auth/oidc/login?return=${encodeURIComponent(oidcReturnPath(location))}`;
}

export function surfaceAuthReturnPath(location) {
  if (location?.pathname !== "/login") return null;
  const requested = new URLSearchParams(location.search || "").get("return");
  return requested?.startsWith("/api/surface-auth/start?") ? requested : null;
}

export function oidcSignInError(code) {
  switch (code) {
    case "not_allowed":
      return "Your account isn't allowed to sign in to AgentHive.";
    case "unavailable":
      return "The identity provider can't be reached right now. Try again in a moment.";
    case "provider_error":
      return "The identity provider returned an error.";
    case "expired":
      return "Sign-in expired. Try again.";
    case "failed":
      return "Sign-in failed. Try again.";
    default:
      return code ? "Sign-in failed. Try again." : "";
  }
}
