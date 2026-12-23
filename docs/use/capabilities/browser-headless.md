# Browser (headless)

Browser (headless) adds a headless Chromium browser as a sidecar container
in the agent's pod. The agent controls it through the Chrome DevTools
Protocol (CDP) on `localhost:9222`. There is no noVNC desktop, no
**Browser** tab, and no external URL.

This is for agents that only need to drive a browser from code — for
example, taking screenshots, running browser tests, or scraping web pages. It
comes with a `browser-headless` skill and a helper script, `cdpshot.mjs`, that
show the agent how.

## How to enable and configure

Add **Browser (headless)** on the **Capabilities** step. It has no
**Configure** options (no external URL to set). It cannot be combined with
the full Browser capability: adding one removes the other.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: yes (the CDP helper runs on the toolbox's `node`)

## Fleet settings

Admins can configure the headless browser image and resource limits on
the Harness page under **Capabilities → Browser (headless) → Fleet settings**.

## See also

- [Browser](browser.md): the full browser with a noVNC desktop
- [The security model](../../concepts/security-model.md): browser sandbox
  trade-offs
