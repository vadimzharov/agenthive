// User-facing hints for common git clone and Kubernetes failures.
const HINTS = [
  [/REMOTE HOST IDENTIFICATION HAS CHANGED|Host key for .* has changed/i, "The host presents a different key than the SSH credential's known_hosts entry. If the host key really changed, update known_hosts; if the cluster reaches a different server for this name, check the DNS used by the cluster nodes."],
  [/Permission denied \(publickey\)/i, "The host doesn't accept the SSH key. Check that the SSH credential attached to this agent has read access to the repository (as a deploy key or a user key)."],
  [/Host key verification failed/i, "The host's SSH key isn't trusted. Check the known_hosts of the SSH credential attached to this agent."],
  [/Remote branch .* not found|couldn't find remote ref/i, "The branch or tag (ref) doesn't exist in this repository."],
  [/Repository not found|repository '.*' not found|does not appear to be a git repository/i, "Check the URL, and that the credential can read the repository: a private repository looks \"not found\" without access."],
  [/could not read Username|Authentication failed|returned error: 40[13]/i, "The host asked for credentials. Use an SSH URL with an SSH credential, or a credential with access to this repository."],
  [/Could not resolve host|Connection timed out|Network is unreachable|Connection refused/i, "The host couldn't be reached. Check the URL, and that the cluster (and this agent's network policies) allow the connection."],
  [/ImagePullBackOff|ErrImagePull|InvalidImageName/, "The image can't be pulled. Check the image and tag (Edit, or the Harness page) and that the cluster can pull from that registry."],
  [/OOMKilled/, "The container ran out of memory. Raise its memory limit."],
  [/CrashLoopBackOff/, "The container keeps exiting. Its last log lines are below. Open Shell to look around, or Edit to change its config."],
  [/Unschedulable/, "No node can run the pod (resources, a volume that can't bind, node selectors). The message says which."],
];

export function hintFor(text) {
  if (!text) return "";
  const hit = HINTS.find(([re]) => re.test(text));
  return hit ? hit[1] : "";
}

export function createFailureDetail(step) {
  const failed = (step?.items || []).find((item) => item.state === "Failed");
  if (!failed) return "";
  return `couldn't clone ${failed.name}: ${failed.error || "git clone failed"}`;
}

export function createFailureBanner(step) {
  const detail = createFailureDetail(step);
  return `Creating failed at "${step?.name || "unknown step"}"${detail ? `: ${detail}` : ""}`;
}

export function retryFailureText(error) {
  return `The last attempt failed: ${error || "unknown error"}`;
}
