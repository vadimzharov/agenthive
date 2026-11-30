import React, { useRef } from "react";
import { Info, Lock, RotateCw, Shield, Globe, Key } from "lucide-react";
import * as Popover from "@radix-ui/react-popover";
import { cn } from "../../lib/utils";
import { gatewayCredentialKey } from "./gatewayKey";

const ICON_MAP = {
  lock: Lock,
  restart: RotateCw,
  shield: Shield,
  globe: Globe,
  key: Key,
  info: Info,
};

const TIPS = {
  name: { t: "Name", what: "The name shown on the Hive and used in default hostnames.", impact: [["lock", "Choose a unique name at creation."]] },
  agent: { t: "Agent", what: "Choose the coding agent you want to use. OpenCode has a web interface; Claude Code and Codex CLI use a terminal.", impact: [["lock", "Can't be changed after creation."]] },
  mode: { t: "Mode", what: "<b>Persistent</b> stays available for ongoing work. <b>Task</b> runs one set of instructions and stops, with its workspace kept for inspection.", impact: [["lock", "Can't be changed after creation."], ["info", "Tasks don't have an agent UI, so UI-only options aren't available."]] },
  restore: { t: "Start from a saved config", what: "Restore a backup from another agent of the same type. Claude Code and Codex backups include logins and session history; OpenCode backups include config files only. For Claude Code, an attached <code>ANTHROPIC_API_KEY</code> takes precedence over a restored subscription login.", impact: [["lock", "Restored once, at creation."]] },
  task: { t: "Task instructions", what: "Tell the agent what to do. It runs these instructions once and stops when finished.", impact: [["lock", "Can't be changed after creation."]] },
  repos: { t: "Repositories", what: "Choose repositories to clone into the workspace when you create the agent.", impact: [["lock", "Cloned once. Editing never clones again."], ["key", "The SSH key in Credentials must have access."], ["info", "Requires the Toolbox."]] },
  branch: { t: "Branch", what: "The branch or tag to check out. Empty: the repository's default branch.", impact: [["lock", "Used once, at clone time."]] },
  subdir: { t: "Clone into a subdirectory", what: "Off: files go straight into <code>/workspace</code>. On: <code>/workspace/&lt;name&gt;</code>. With two or more repos each always gets its own folder.", impact: [["lock", "Set at creation."]] },
  sshurl: { t: "SSH URL", what: "Any repository the deploy key can read: <code>git@host:org/repo.git</code> or <code>ssh://…</code>. HTTPS URLs aren't supported.", impact: [["info", "Not saved to the Repositories page."]] },
  llm: { t: "LLM gateway", what: "Route model requests through a saved gateway or a compatible proxy. Choose <b>None</b> to use the agent's provider login.", impact: [["restart", "Changes to a persistent agent show Restart pending and apply when you restart it."]] },
  image: { t: "Image", what: "The agent's container image. It defaults to the agent type's image from Harness; override only to pin a version.", impact: [["shield", "Available values depend on field access settings."], ["restart", "Changes to a persistent agent show Restart pending and apply when you restart it."]] },
  storage: { t: "Storage", what: "Set sizes for settings and session state (<b>Config</b>), other saved data (<b>Data</b>), and project files (<b>Workspace</b>).", impact: [["lock", "Choose sizes at creation. Editing does not reliably resize existing volumes."]] },
  retention: { t: "On delete", what: "Controls eligible bound volumes when the agent namespace is deleted. <b>Delete</b> deletes the namespace and PVCs but leaves PV reclaim policies unchanged, so backing storage may survive. <b>Retain</b> marks bound config, data, workspace, and editor PVs Retain; BuildKit and registry PVs are not included and follow their own reclaim policies.", impact: [["info", "Takes effect when the agent is deleted. Deletion may be irreversible; recovery depends on the storage reclaim policy."]] },
  runtime: { t: "Runtime class", what: "Choose an available runtime, such as gVisor, for stronger workload isolation.", impact: [["shield", "Available values depend on field access settings."], ["restart", "Changes to a persistent agent show Restart pending and apply when you restart it."]] },
  uiAccess: { t: "Agent UI access", what: "Publishes the agent's own UI on a hostname of its own, behind a password. Off: it opens only inside the agent page.", impact: [["globe", "Reachable by anyone who can reach that hostname."]] },
  ocjson: { t: "opencode.json", what: "opencode's own config file. AgentHive manages <code>provider.llm</code> and <code>model</code>; everything else stays as you write it.", impact: [["restart", "Saving does not restart it. The agent shows Restart pending; restart when ready to apply the change."]] },
  external: { t: "External URL", what: "Gives this tool a hostname of its own, behind a password. Off: it opens only embedded in the agent page.", impact: [["globe", "Reachable by anyone who can reach that hostname."]] },
  host: { t: "Host", what: "The hostname for this URL. By default it's derived from the agent's name.", impact: [["shield", "Only admins can change it."]] },
  password: { t: "Password", what: "The basic-auth password for this URL. Empty: AgentHive generates one.", impact: [["key", "Write-only: it's never shown again."]] },
  caps: { t: "Capabilities", what: "Tools and services that run next to the agent: a sidecar, a namespace of their own, a skill. Each one is a hex on the Hive.", impact: [["restart", "Changes to a persistent agent show Restart pending and apply when you restart it."], ["shield", "Some raise the pod security level."]] },
  toolImage: { t: "Toolbox image", what: "The CLI tools (git, ssh, node, kubectl, helm, buildctl…) the agent can use. Images come from the Harness toolbox list.", impact: [["restart", "Changes to a persistent agent show Restart pending and apply when you restart it."], ["info", "Some capabilities rely on its tools."]] },
  delivery: { t: "Delivery", what: "How the toolbox reaches the agent: copied by an init container (default), or mounted as an image volume.", impact: [["shield", "Administrator setting."], ["restart", "Changes to a persistent agent show Restart pending and apply when you restart it."]] },
  regCreds: { t: "Registry credentials", what: "Saved registry logins that Docker build uses to push and pull.", impact: [["key", "Only names are shown, never the values."], ["restart", "Changing them restarts buildkitd."]] },
  sandboxNs: { t: "Sandbox namespace", what: "A namespace of the agent's own where it may deploy with kubectl and helm.", impact: [["shield", "Admin only. The agent gets rights there and nowhere else."]] },
  skills: { t: "Skills", what: "Instructions the agent reads, one <code>SKILL.md</code> each. Capability skills come and go with their capability; the others come from the Harness skill library.", impact: [["restart", "Changes to a persistent agent show Restart pending and apply when you restart it."]] },
  ssh: { t: "SSH deploy key", what: "The SSH key the agent uses for git: cloning repositories at creation and pulling or pushing later.", impact: [["key", "Needs access to every repository you clone."], ["restart", "Changes to a persistent agent show Restart pending and apply when you restart it."]] },
  env: { t: "Environment secrets", what: "Saved secrets whose keys become environment variables in the agent.", impact: [["key", "Only variable names are shown, never the values."], ["restart", "Changes to a persistent agent show Restart pending and apply when you restart it."]] },
  psa: { t: "Pod security", what: "The Pod Security level enforced on the agent's namespace. <b>restricted</b> always — the browser sidecar also runs under restricted (non-root, read-only root filesystem).", impact: [["info", "Buildkitd runs in its own namespace and doesn't affect the agent namespace PSA."]] },
};

function renderHTML(str) {
  return { __html: str };
}

export function HintButton({ tip, className, agentType }) {
  const tipData = TIPS[tip];
  const impacts = tip === "llm" && agentType
    ? [...(tipData.impact || []), ["key", `Add the key as an environment secret named <code>${gatewayCredentialKey(agentType)}</code>.`]]
    : tipData?.impact;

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
              {impacts && impacts.length > 0 && (
                <ul className="list-none space-y-1.5 border-t border-border pt-2">
                  {impacts.map(([icon, text], i) => {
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
