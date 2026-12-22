// Returns the handoff summary for the current task run, or null.
// Only returns a value when the instance is a task-mode agent,
// the taskHandoff field exists, and its `run` matches the current
// task run number (instance.spec.taskRun, defaulting to 1). A disabled
// handoff (the agent wasn't asked for one) returns null: nothing to show.
export function currentTaskHandoff(instance) {
  if (!instance || instance.spec?.mode !== "task") return null;
  const th = instance.taskHandoff;
  if (!th) return null;
  const taskRun = instance.spec.taskRun ?? 1;
  if (th.run !== taskRun) return null;
  if (th.state === "disabled") return null;
  return th;
}
