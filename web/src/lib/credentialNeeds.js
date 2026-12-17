export function credentialNeedsValueBanner(count) {
  if (count === 1) return "1 of your credentials needs a value.";
  return `${count} of your credentials need values.`;
}

export function isMissingRestoredCredentialValueError(message) {
  return /credential.*need a value after a restore/i.test(message || "");
}
