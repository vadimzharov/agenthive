import test from "node:test";
import assert from "node:assert/strict";
import { oidcLoginURL, oidcReturnPath, oidcSignInError, signInPageType } from "./signIn.js";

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
