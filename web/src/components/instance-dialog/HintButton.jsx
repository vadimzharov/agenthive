import React, { useRef } from "react";
import { Info, Lock, RotateCw, Shield, Globe, Key } from "lucide-react";
import * as Popover from "@radix-ui/react-popover";
import { cn } from "../../lib/utils";

const ICON_MAP = {
  lock: Lock,
  restart: RotateCw,
  shield: Shield,
  globe: Globe,
  key: Key,
  info: Info,
};

const TIPS = {
  name: { t: "Name", what: "The agent's name on the Hive, in its default hostnames and in API calls. Lowercase letters, digits and '-'.", impact: [["lock", "Set at creation."]] },
  agent: { t: "Agent", what: "Which coding agent runs: opencode (web UI + terminal), Claude Code or Codex CLI (terminal UI). It decides the container image, the UI and which settings apply.", impact: [["lock", "Set at creation."]] },
  mode: { t: "Mode", what: "<b>Persistent</b> runs until you delete it, with its UI, terminal and workspace. <b>Task</b> runs your instructions once as a Job and stops; its workspace stays for inspection.", impact: [["lock", "Set at creation."], ["info", "Task mode has no UI, so UI-only capabilities (IDE, terminal URL) aren't offered."]] },
  restore: { t: "Start from a saved config", what: "Restores the agent's config directory (settings, logins, session history) from a snapshot saved with <b>Save config</b> on another agent of the same type.", impact: [["lock", "Applied once, at creation."]] },
  task: { t: "Task instructions", what: "What the agent should do. It starts with this as its prompt, works without a human in the loop, and exits when it's done.", impact: [["lock", "Set at creation."]] },
  repos: { t: "Repositories", what: "Git repositories cloned into <code>/workspace</code> when the agent is created, by a Job that runs before the agent starts.", impact: [["lock", "Cloned once, at creation. Editing the agent never re-clones."], ["key", "Cloned with the SSH deploy key (Credentials)."], ["info", "Needs the toolbox (git)."]] },
  branch: { t: "Branch", what: "The branch or tag to check out. Empty: the repository's default branch.", impact: [["lock", "Used once, at clone time."]] },
  subdir: { t: "Clone into a subdirectory", what: "Off: files go straight into <code>/workspace</code>. On: <code>/workspace/&lt;name&gt;</code>. With two or more repos each always gets its own folder.", impact: [["lock", "Set at creation."]] },
  sshurl: { t: "SSH URL", what: "Any repository the deploy key can read: <code>git@host:org/repo.git</code> or <code>ssh://…</code>. HTTPS URLs aren't supported.", impact: [["info", "Not saved to the Repositories page."]] },
  llm: { t: "LLM gateway", what: "Routes the agent's model calls through a saved LLM endpoint and fills in its model list. <b>None</b>: the agent signs in to its provider itself.", impact: [["restart", "Saving a change restarts the agent."], ["key", "The key comes from an env secret named <code>LLM_API_KEY</code>."]] },
  image: { t: "Image", what: "The agent's container image. It defaults to the agent type's image from Harness; override only to pin a version.", impact: [["shield", "Admin only."], ["restart", "Changing it restarts the agent."]] },
  storage: { t: "Storage", what: "Sizes of the agent's three volumes: <b>Config</b>, <b>Data</b> and <b>Workspace</b> (<code>/workspace</code>).", impact: [["info", "Can be edited later; PVC expansion depends on storage support. Volumes can't shrink."]] },
  retention: { t: "On delete", what: "What AgentHive does to eligible bound PVs when deleting the agent. <b>Delete</b> leaves the reclaim policy unchanged. <b>Retain</b> marks supported PVs Retain; BuildKit cache and registry volumes aren't included.", impact: [["info", "Takes effect when the agent is deleted."]] },
  runtime: { t: "Runtime class", what: "The Kubernetes RuntimeClass the agent's pod runs with, for example gVisor for stronger isolation.", impact: [["shield", "May be restricted by user-field gating."], ["restart", "Changing it restarts the agent."]] },
  uiAccess: { t: "Agent UI access", what: "Publishes the agent's own UI on a hostname of its own, behind a password. Off: it opens only inside the agent page.", impact: [["globe", "Reachable by anyone who can reach that hostname."]] },
  ocjson: { t: "opencode.json", what: "opencode's own config file. AgentHive manages <code>provider.llm</code> and <code>model</code>; everything else stays as you write it.", impact: [["restart", "Saving a change restarts the agent."]] },
  external: { t: "External URL", what: "Gives this tool a hostname of its own, behind a password. Off: it opens only embedded in the agent page.", impact: [["globe", "Reachable by anyone who can reach that hostname."]] },
  host: { t: "Host", what: "The hostname for this URL. By default it's derived from the agent's name.", impact: [["shield", "Only admins can change it."]] },
  password: { t: "Password", what: "The basic-auth password for this URL. Empty: AgentHive generates one.", impact: [["key", "Write-only: it's never shown again."]] },
  caps: { t: "Capabilities", what: "Tools and services that run next to the agent: a sidecar, a namespace of their own, a skill. Each one is a hex on the Hive.", impact: [["restart", "Adding or removing one restarts the agent's pod."], ["shield", "Some raise the pod security level."]] },
  toolImage: { t: "Toolbox image", what: "The CLI tools (git, ssh, node, kubectl, helm, buildctl…) the agent can use. Images come from the Harness toolbox list.", impact: [["restart", "Changing it restarts the agent."], ["info", "Some capabilities rely on its tools."]] },
  delivery: { t: "Delivery", what: "How the toolbox reaches the agent: copied by an init container (default), or mounted as an image volume.", impact: [["shield", "Admin only."], ["restart", "Changing it restarts the agent."]] },
  regCreds: { t: "Registry credentials", what: "Saved registry logins that Docker build uses to push and pull.", impact: [["key", "Only names are shown, never the values."], ["restart", "Changing them restarts buildkitd."]] },
  sandboxNs: { t: "Sandbox namespace", what: "A namespace of the agent's own where it may deploy with kubectl and helm.", impact: [["shield", "Admin only. The agent gets rights there and nowhere else."]] },
  skills: { t: "Skills", what: "Instructions the agent reads, one <code>SKILL.md</code> each. Capability skills come and go with their capability; the others come from the Harness skill library.", impact: [["restart", "Adding or removing one restarts the agent's pod."]] },
  ssh: { t: "SSH deploy key", what: "The SSH key the agent uses for git: cloning repositories at creation and pulling or pushing later.", impact: [["key", "Needs access to every repository you clone."], ["restart", "Changing it restarts the agent."]] },
  env: { t: "Environment secrets", what: "Saved secrets whose keys become environment variables in the agent.", impact: [["key", "Only variable names are shown, never the values."], ["restart", "Changing them restarts the agent."]] },
  psa: { t: "Pod security", what: "The Pod Security level enforced on the agent's namespace. <b>restricted</b> always — the browser sidecar also runs under restricted (non-root, read-only root filesystem).", impact: [["info", "Buildkitd runs in its own namespace and doesn't affect the agent namespace PSA."]] },
};

function renderHTML(str) {
  return { __html: str };
}

export function HintButton({ tip, className }) {
  const tipData = TIPS[tip];

  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        <button
          type="button"
          className={cn(
            "inline-flex h-4 w-4 shrink-0 items-center justify-center rounded-full border border-border text-muted-foreground transition-colors hover:border-accent hover:text-accent",
            className
          )}
          aria-label={`About ${tipData?.t || tip}`}
        >
          <Info className="h-3 w-3" />
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          className="z-[70] w-[310px] max-w-[calc(100vw-16px)] rounded-lg border border-accent/50 bg-card p-3 shadow-xl"
          sideOffset={6}
          align="start"
          side="bottom"
          avoidCollisions
          aria-label={tipData?.t}
        >
          {tipData && (
            <>
              <p className="mb-1 text-sm font-semibold">{tipData.t}</p>
              <p
                className="mb-2 text-xs leading-relaxed text-muted-foreground"
                dangerouslySetInnerHTML={renderHTML(tipData.what)}
              />
              {tipData.impact && tipData.impact.length > 0 && (
                <ul className="space-y-1.5 border-t border-border pt-2">
                  {tipData.impact.map(([icon, text], i) => {
                    const Icon = ICON_MAP[icon] || Info;
                    return (
                      <li key={i} className="flex items-start gap-2 text-xs">
                        <Icon className="mt-0.5 h-3 w-3 shrink-0 text-accent" />
                        <span dangerouslySetInnerHTML={renderHTML(text)} />
                      </li>
                    );
                  })}
                </ul>
              )}
            </>
          )}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

export function SchemaHint({ description }) {
  if (!description) return null;

  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        <button
          type="button"
          className="inline-flex h-4 w-4 shrink-0 items-center justify-center rounded-full border border-border text-muted-foreground transition-colors hover:border-accent hover:text-accent"
          aria-label="Field description"
        >
          <Info className="h-3 w-3" />
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          className="z-[70] w-[280px] max-w-[calc(100vw-16px)] rounded-lg border border-accent/50 bg-card p-3 shadow-xl"
          sideOffset={6}
          align="start"
          side="bottom"
          avoidCollisions
        >
          <p className="text-xs leading-relaxed text-muted-foreground">{description}</p>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
