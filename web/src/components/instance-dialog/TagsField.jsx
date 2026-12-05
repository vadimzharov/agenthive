import React, { useState } from "react";

const reserved = new Set(["type", "mode", "owner", "cap", "parent", "toolbox"]);
const part = /^[a-z0-9](?:[a-z0-9._-]{0,61}[a-z0-9])?$/;
export function normalizeUserTags(text) {
  const tags = [...new Set(text.split(/[\n,]/).map((tag) => tag.trim().toLowerCase()).filter(Boolean))].sort();
  if (tags.length > 20) return { tags, error: "Tags must contain at most 20 entries." };
  const keys = new Set();
  for (const tag of tags) {
    const [key, value, ...extra] = tag.split(":");
    if (extra.length || !part.test(key) || (value !== undefined && !part.test(value))) return { tags, error: `Invalid tag “${tag}”. Use a plain tag or key:value.` };
    if (reserved.has(key)) return { tags, error: `Tag key “${key}” is reserved.` };
    if (keys.has(key)) return { tags, error: `Only one value is allowed for key “${key}”.` };
    keys.add(key);
  }
  return { tags, error: "" };
}

export function TagsField({ value = [], onChange }) {
  const [text, setText] = useState(value.join("\n"));
  const result = normalizeUserTags(text);
  return <div className="space-y-1.5"><label className="block text-xs font-semibold">Tags</label><textarea aria-label="Tags" value={text} onChange={(event) => { setText(event.target.value); const parsed = normalizeUserTags(event.target.value); if (!parsed.error) onChange(parsed.tags); }} placeholder="team:payments, experimental" className="w-full rounded-md border border-border bg-background px-2 py-1.5 text-sm" rows={2} /><p className="text-xs text-muted-foreground">Comma or newline separated. Use lowercase letters, digits, ., _ and -; key:value tags are supported.</p>{result.error && <p role="alert" className="text-xs text-destructive">{result.error}</p>}</div>;
}
