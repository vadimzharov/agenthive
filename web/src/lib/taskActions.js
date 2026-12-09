const FINISHED = new Set(["Succeeded", "Failed"]);

export function canContinueTask(task, definition) {
  return FINISHED.has(task?.status) && task?.continuable === true && definition?.canContinue === true;
}
