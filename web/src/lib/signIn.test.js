import test from "node:test";
import assert from "node:assert/strict";
import { logoutRedirect, oidcLoginURL, oidcReturnPath, oidcSignInError, signInOptions, signInPageType, surfaceAuthReturnPath } from "./signIn.js";

test("signInPageType selects the signed-out page for each auth mode", () => {
  assert.equal(signInPageType(null, true, "agents"), "loading");
  assert.equal(signInPageType("local", true, "agents"), "local");
  assert.equal(signInPageType("oidc", true, "agents"), "oidc");
  assert.equal(signInPageType("proxy", true, "agents"), "expired");
  assert.equal(signInPageType("oidc", false, "login"), "oidc");
  assert.equal(signInPageType("oidc", false, "agents"), null);
});

test("OIDC return path removes only signin_error from path and search", () => {
  const location = { pathname: "/agents/demo/terminal", search: "?tab=terminal&signin_error=expired&tag=go" };
  assert.equal(oidcReturnPath(location), "/agents/demo/terminal?tab=terminal&tag=go");
  assert.equal(oidcLoginURL(location), "/api/auth/oidc/login?return=%2Fagents%2Fdemo%2Fterminal%3Ftab%3Dterminal%26tag%3Dgo");
});


test("OIDC sign-in error messages use fixed safe copy", () => {
  assert.equal(oidcSignInError("unavailable"), "The identity provider can't be reached right now. Try again in a moment.");
});

test("surface auth return is read only on login and accepts only the start route", () => {
  assert.equal(surfaceAuthReturnPath({ pathname: "/agents", search: "?return=%2Fapi%2Fsurface-auth%2Fstart%3Fhost%3Da" }), null);
  assert.equal(surfaceAuthReturnPath({ pathname: "/login", search: "?return=%2Fagents%2Fone" }), null);
  assert.equal(surfaceAuthReturnPath({ pathname: "/login", search: "?return=%2Fapi%2Fsurface-auth%2Fstart%3Fhost%3Da" }), "/api/surface-auth/start?host=a");
});

test("sign-in controls follow auth config, including older servers", () => {
  assert.deepEqual(signInOptions({ mode: "oidc", oidcDisplayName: "Example SSO", localEnabled: true }, true, "agents"), { type: "oidc", showOIDC: true, showLocal: true });
  assert.deepEqual(signInOptions({ mode: "oidc", oidcDisplayName: "Example SSO", localEnabled: false }, true, "agents"), { type: "oidc", showOIDC: true, showLocal: false });
  assert.deepEqual(signInOptions({ mode: "oidc" }, true, "agents"), { type: "oidc", showOIDC: true, showLocal: false });
  assert.deepEqual(signInOptions({ mode: "local" }, true, "agents"), { type: "local", showOIDC: false, showLocal: true });
  assert.deepEqual(signInOptions({ mode: "proxy" }, true, "agents"), { type: "expired", showOIDC: false, showLocal: false });
  assert.deepEqual(signInOptions({ mode: "oidc", localEnabled: true }, false, "agents"), { type: null, showOIDC: false, showLocal: false });
});

test("logout follows a server redirect only when the session requires it", () => {
  assert.equal(logoutRedirect({ logoutURL: "https://idp.example/logout" }), "https://idp.example/logout");
  assert.equal(logoutRedirect({}), null);
  assert.equal(logoutRedirect(null), null);
});
