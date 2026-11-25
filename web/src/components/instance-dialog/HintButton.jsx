import React, { useEffect, useRef, useState } from "react";
import { Info, Lock, RotateCw, Shield, Globe, Key } from "lucide-react";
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
  storage: { t: "Storage", what: "Sizes of the agent's three volumes: <b>Config</b>, <b>Data</b> and <b>Workspace</b> (<code>/workspace</code>).", impact: [["lock", "Set at creation. Volumes can't shrink later."]] },
  retention: { t: "On delete", what: "What happens to the agent's volumes when deleted. <b>Delete</b> removes them. <b>Retain</b> keeps the PersistentVolumes.", impact: [["info", "Takes effect when the agent is deleted."]] },
  runtime: { t: "Runtime class", what: "The Kubernetes RuntimeClass the agent's pod runs with, for example gVisor for stronger isolation.", impact: [["shield", "Admin only."], ["restart", "Changing it restarts the agent."]] },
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
  psa: { t: "Pod security", what: "The Pod Security level enforced on the agent's namespace. <b>restricted</b> by default, <b>baseline</b> with the browser.", impact: [["info", "Docker build doesn't raise it: buildkitd runs in its own namespace."]] },
};

function renderHTML(str) {
  return { __html: str };
}

export function HintButton({ key, className }) {
  const tip = TIPS[key];
  if (!tip) return null;

  const [open, setOpen] = useState(false);
  const btnRef = useRef(null);
  const popRef = useRef(null);

  useEffect(() => {
    if (!open) return;
    const handler = (e) => {
      if (popRef.current && !popRef.current.contains(e.target) && btnRef.current && !btnRef.current.contains(e.target)) {
        setOpen(false);
      }
    };
    const esc = (e) => { if (e.key === "Escape") setOpen(false); };
    document.addEventListener("mousedown", handler);
    document.addEventListener("keydown", esc);
    window.addEventListener("scroll", handler, true);
    return () => {
      document.removeEventListener("mousedown", handler);
      document.removeEventListener("keydown", esc);
      window.removeEventListener("scroll", handler, true);
    };
  }, [open]);

  useEffect(() => {
    if (!open || !popRef.current || !btnRef.current) return;
    const rect = btnRef.current.getBoundingClientRect();
    const pop = popRef.current;
    const pw = pop.offsetWidth;
    const ph = pop.offsetHeight;
    const left = Math.max(8, Math.min(rect.left, window.innerWidth - pw - 8));
    let top = rect.bottom + 6;
    if (top + ph > window.innerHeight - 8) {
      top = Math.max(8, rect.top - ph - 6);
    }
    pop.style.left = left + "px";
    pop.style.top = top + "px";
  }, [open]);

  return (
    <>
      <button
        ref={btnRef}
        type="button"
        className={cn(
          "inline-flex h-4 w-4 shrink-0 items-center justify-center rounded-full border border-border text-muted-foreground transition-colors hover:border-accent hover:text-accent",
          open && "border-accent text-accent",
          className
        )}
        aria-label={`About ${tip.t}`}
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        <Info className="h-3 w-3" />
      </button>
      {open && (
        <div
          ref={popRef}
          className="fixed z-[70] w-[310px] max-w-[calc(100vw-16px)] rounded-lg border border-accent/50 bg-card p-3 shadow-xl"
          role="dialog"
          aria-label={tip.t}
        >
          <p className="mb-1 text-sm font-semibold">{tip.t}</p>
          <p
            className="mb-2 text-xs leading-relaxed text-muted-foreground"
            dangerouslySetInnerHTML={renderHTML(tip.what)}
          />
          {tip.impact && tip.impact.length > 0 && (
            <ul className="space-y-1.5 border-t border-border pt-2">
              {tip.impact.map(([icon, text], i) => {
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
        </div>
      )}
    </>
  );
}
