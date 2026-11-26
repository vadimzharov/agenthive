/**
 * computeBlockingState — pure helper for the New Instance / Edit dialog footer.
 *
 * Given the step list (STEPS), the per-step status strings ("error" | "warning" | ""),
 * and the name-level errors, returns:
 *   { blocked: boolean, firstStep: number | null, target: "name" | "step" | null, message: string }
 * `target` says whether the name (in the header) or the step `firstStep` needs fixing.
 *
 * Rules:
 * - Any step with status "error" blocks Create / Save.
 * - "warning" never blocks.
 * - An invalid name (bad characters, precheck collision) blocks.
 * - A missing name does NOT block — the button stays enabled so the user
 *   can click Create and learn "Name is required".
 * - `message` names the first thing to fix, e.g. "Fix Capabilities to create."
 *   or "Fix the name (top) to create.".
 */
export function computeBlockingState(steps, stepStatuses, nameErrors, editing) {
  // Separate "missing name" from real name errors.
  // A name error that says "Name is required" is NOT blocking.
  const blockingNameErrors = nameErrors.filter(
    (e) => e !== "Name is required",
  );

  // Check for step errors.
  let firstErrorStep = null;
  for (let i = 0; i < stepStatuses.length; i++) {
    if (stepStatuses[i] === "error") {
      firstErrorStep = i;
      break;
    }
  }

  // Name error takes priority (step 0, "Agent").
  if (blockingNameErrors.length > 0) {
    return {
      blocked: true,
      firstStep: 0,
      target: "name",
      message: "Fix the name (top) to create.",
    };
  }

  if (firstErrorStep !== null) {
    const step = steps[firstErrorStep];
    const label = step.label;
    return {
      blocked: true,
      firstStep: firstErrorStep,
      target: "step",
      message: editing
        ? `Fix ${label} to save.`
        : `Fix ${label} to create.`,
    };
  }

  return { blocked: false, firstStep: null, target: null, message: "" };
}
