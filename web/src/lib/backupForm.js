// Returns true when the backup form is ready to submit: preview done,
// signature current, name available, no unresolved credentials, no
// duplicate name among the given instances.
export function backupCanCreate(plan, planSignature, currentSignature, previewing, duplicate) {
  return !!(plan && planSignature === currentSignature && !previewing && plan.nameAvailable && !plan.unresolved && !duplicate);
}
