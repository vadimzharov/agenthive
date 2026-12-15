// Deletion protection in the edit dialog (#1010).

// deletionProtectionChanged reports whether the checkbox differs from the
// saved agent. The API omits the field when protection is off.
export function deletionProtectionChanged(form, spec) {
  return (form?.deletionProtection === true) !== (spec?.deletionProtection === true);
}

// onlyDeletionProtectionChanged reports whether the checkbox is the only
// difference between the form and the form as it was opened. Such a save
// calls PUT /api/instances/{id}/deletion-protection instead of a full update.
export function onlyDeletionProtectionChanged(form, initialForm, spec) {
  if (!deletionProtectionChanged(form, spec)) return false;
  const strip = (value) => ({ ...value, deletionProtection: false });
  return JSON.stringify(strip(form)) === JSON.stringify(strip(initialForm));
}
