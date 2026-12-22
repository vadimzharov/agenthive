// Returns the handoff summary for the current task run, or null.
// Only returns a value when the instance is a task-mode agent,
// the taskHandoff field exists, and its `run` matches the current
// task run number (instance.spec.taskRun, defaulting to 1).
export function currentTaskHandoff(instance) {
  if (!instance || instance.spec?.mode !== "task") return null;
  const th = instance.taskHandoff;
  if (!th) return null;
  const taskRun = instance.spec.taskRun ?? 1;
  if (th.run !== taskRun) return null;
  return th;
}
