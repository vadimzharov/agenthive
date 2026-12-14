export const DELIVERY_BADGE = {
  started: "bg-emerald-950 text-emerald-300",
  rejected: "bg-red-950 text-red-300",
  failed: "bg-red-950 text-red-300",
  "needs secret": "bg-amber-950 text-amber-300",
};

export function lastDeliveryStatus(webhook) {
  if (!webhook.hasSecret) return "needs secret";
  return visibleDeliveries(webhook.status?.history)[0]?.result || null;
}

export function visibleDeliveries(history) {
  return (history || []).filter((delivery) => delivery.result !== "ignored");
}

export function webhookEnabledUpdate(webhook, enabled) {
  const { name, description, auth, filters, variables, prompt, repositories, target, duplicates, maxPerHour } = webhook;
  return { name, description, enabled, auth, filters, variables, prompt, repositories, target, duplicates, maxPerHour };
}

export function canManageWebhook(user, webhook) {
  return Boolean(user?.subject && webhook?.owner === user.subject);
}

export function webhookSecretRotationRequest(generate, pastedSecret) {
  return generate ? { generateSecret: true } : { secret: pastedSecret };
}
