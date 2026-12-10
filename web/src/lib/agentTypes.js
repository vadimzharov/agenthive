import { Code2, Pi, Sparkles, Terminal } from "lucide-react";

// Per-agent icon for tile pickers (InstanceDialog's Agent type field).
export const AGENT_TYPE_ICON = {
  opencode: Code2,
  claude: Sparkles,
  codex: Terminal,
  pi: Pi,
};

// Concise agent-specific sign-in and gateway guidance for the type picker.
export const AGENT_TYPE_INFO = {
  pi: "Open the terminal and run `/login` to sign in.",
};
