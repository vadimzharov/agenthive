export function isFinishedChild(instance) {
  // Same rule as the server's child limit (checkChildLimit): only the task
  // status counts. phase can read "Failed" for a task whose provisioning is
  // still being retried, which the server still counts as active.
  return instance?.spec?.mode === "task" && ["Succeeded", "Failed"].includes(instance.taskStatus);
}

export function childCounts(children, limit) {
  const active = children.filter((child) => !isFinishedChild(child));
  return { active: active.length, finished: children.length - active.length, limit: Number(limit) || 0 };
}

// Keep roots in their existing order and insert each direct child after its
// parent. Orphans remain visible as flat rows and carry a display marker.
export function groupInstances(instances) {
  const byId = new Map(instances.map((item) => [item.spec.id, item]));
  const children = new Map();
  const roots = [];
  for (const item of instances) {
    const parentId = item.spec.parentId;
    if (parentId && byId.has(parentId)) children.set(parentId, [...(children.get(parentId) || []), item]);
    else roots.push({ instance: item, orphan: !!parentId });
  }
  return roots.flatMap(({ instance, orphan }) => [
    { instance, orphan, child: false },
    ...(children.get(instance.spec.id) || []).map((child) => ({ instance: child, child: true, parent: instance })),
  ]);
}

export function accessCapabilityState({ available, unavailableReason, isChild, active, limit, selected }) {
  if (isChild && !selected) return { visible: false, disabled: true, reason: "Child agents cannot create children" };
  if (available === false) return { visible: true, disabled: true, reason: unavailableReason || "Unavailable" };
  if (!selected && limit > 0 && active >= limit) return { visible: true, disabled: true, reason: `Child limit reached (${active} of ${limit})` };
  return { visible: true, disabled: false, reason: "" };
}

// effectiveChildLimit is the child limit the server enforces (#1151): the
// API's effectiveMaxChildren, else the agent's own maxChildren, else the
// built-in fleet default of 3 (older servers without the field).
export function effectiveChildLimit(instance) {
  return instance?.effectiveMaxChildren ?? instance?.spec?.capabilities?.["agenthive-access"]?.maxChildren ?? 3;
}
