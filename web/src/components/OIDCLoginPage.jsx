import React, { useEffect } from "react";
import { DOCS } from "../lib/docsLinks";
import { oidcLoginURL, oidcSignInError } from "../lib/signIn.js";
import { LoginForm } from "./LoginPage.jsx";

export function OIDCLoginPage({ displayName = "", errorCode = "", localEnabled = false, onLogin, loginError }) {
  const error = oidcSignInError(errorCode);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    if (!params.has("signin_error")) return;
    params.delete("signin_error");
    const search = params.toString();
    const nextURL = `${window.location.pathname}${search ? `?${search}` : ""}${window.location.hash}`;
    window.history.replaceState(window.history.state, "", nextURL);
  }, []);

  return (
    <div className="flex items-center justify-center min-h-[80vh]">
      <div className="w-full max-w-sm">
        <div className="text-center mb-8">
          <h1 className="font-mono text-xl font-bold tracking-tight">AgentHive</h1>
          <p className="text-sm text-muted-foreground mt-1">Sign in to continue</p>
        </div>
        <div className="space-y-4">
          {error && <p className="text-sm text-destructive" role="alert">{error}</p>}
          <button
            type="button"
            onClick={() => window.location.assign(oidcLoginURL(window.location))}
            className="w-full py-2 px-4 bg-accent text-accent-foreground rounded-md text-sm font-medium hover:bg-accent/90 transition-colors"
          >
            Sign in with {displayName || "SSO"}
          </button>
        </div>
        {localEnabled && (
          <>
            <div className="my-6 flex items-center gap-3 text-xs text-muted-foreground" role="separator">
              <span className="h-px flex-1 bg-border" />
              <span>or sign in with a local account</span>
              <span className="h-px flex-1 bg-border" />
            </div>
            <LoginForm onLogin={onLogin} error={loginError} />
          </>
        )}
        <div className="mt-4 text-center">
          <a href={DOCS.index} target="_blank" rel="noopener" className="text-sm text-muted-foreground hover:text-foreground transition-colors">
            Documentation
          </a>
        </div>
      </div>
    </div>
  );
}
