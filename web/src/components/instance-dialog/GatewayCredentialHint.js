import React from "react";
import { gatewayCredentialKey } from "./gatewayKey.js";

export function GatewayCredentialHint({ agentType }) {
  return React.createElement(
    React.Fragment,
    null,
    "Add the gateway key as an environment secret named ",
    React.createElement("code", { className: "rounded bg-muted px-1" }, gatewayCredentialKey(agentType)),
    " in Credentials.",
  );
}
