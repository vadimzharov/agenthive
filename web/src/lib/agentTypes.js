import { Code2, Pi, Sparkles, Terminal } from "lucide-react";

// Per-agent icon for tile pickers (InstanceDialog's Agent type field).
export const AGENT_TYPE_ICON = {
  opencode: Code2,
  claude: Sparkles,
  codex: Terminal,
  pi: Pi,
};

// Mirrors AGENT_TYPE_INFO in web/app.js exactly.
export const AGENT_TYPE_INFO = {
  opencode: "Exposed via opencode's own web UI (the main URL below).",
  claude:
    "Exposed via a terminal in the browser (ttyd+tmux) -- Claude Code has no native web UI. " +
    "Two ways to authenticate: attach an env credential named exactly ANTHROPIC_API_KEY below " +
    "(metered API billing, works immediately, no extra steps); or skip that and, after creating " +
    "the instance, open its terminal and run `claude auth login` to sign in with a Claude " +
    "subscription (Pro/Max) instead -- a one-time interactive login (it gives you a URL to open in " +
    "any browser) that persists across restarts, since it's saved on the instance's own config " +
    "volume. The subscription path ties that instance to whichever account logs in, not a " +
    "shareable credential the way the API key is -- worth it for a single personal instance, " +
    "less so across a fleet of them.",
  codex:
    "Exposed via a terminal in the browser (ttyd+tmux) -- Codex CLI has no native web UI either. " +
    "Two ways to authenticate: attach an env credential named exactly CODEX_API_KEY below (works " +
    "immediately, no extra steps); or skip that and, after creating the instance, open its terminal " +
    "and run `codex login` to sign in with a ChatGPT account instead -- saved on the instance's own " +
    "config volume, same persistence/sharing tradeoff as Claude Code's subscription login above.",
  pi:
    "Exposed via a terminal in the browser (ttyd+tmux). To sign in with a provider, open the terminal " +
    "and run `/login`; pi saves that login in its config, which AgentHive includes in Save config. " +
    "For the AgentHive LLM gateway, attach an env credential named `LLM_API_KEY` below. AgentHive " +
    "generates `models.json` and selects the gateway model at creation. Changing the gateway later " +
    "does not change pi's default model; choose one with `/model` in the terminal. Tasks run with " +
    "plain text output and support Continue through pi sessions.",
};
