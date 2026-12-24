export const DEFAULT_EXPIRY_DAYS = 30;
export const MAX_EXPIRY_DAYS = 90;

export function resolveAPIKeyExpiry(settings) {
  return {
    defaultExpiryDays: settings?.defaultExpiryDays || DEFAULT_EXPIRY_DAYS,
    maxExpiryDays: settings?.maxExpiryDays || MAX_EXPIRY_DAYS,
  };
}

export function validateAPIKeyExpiry(value, maxExpiryDays) {
  const days = Number(value);
  if (!Number.isInteger(days) || days < 1 || days > maxExpiryDays) {
    return `Expiry must be between 1 and ${maxExpiryDays} days.`;
  }
  return "";
}
