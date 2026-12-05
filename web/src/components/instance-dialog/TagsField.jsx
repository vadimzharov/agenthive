import React, { useEffect, useState } from "react";
import { normalizeUserTags } from "./tags.js";

export function TagsField({ value = [], onChange }) {
  const [text, setText] = useState(value.join("\n"));
  useEffect(() => setText(value.join("\n")), [value]);
  const result = normalizeUserTags(text);
  return <div className="space-y-1.5"><label className="block text-xs font-semibold">Tags</label><textarea aria-label="Tags" value={text} onChange={(event) => { setText(event.target.value); const parsed = normalizeUserTags(event.target.value); if (!parsed.error) onChange(parsed.tags); }} placeholder="team:payments, experimental" className="w-full rounded-md border border-border bg-background px-2 py-1.5 text-sm" rows={2} /><p className="text-xs text-muted-foreground">Comma or newline separated. Use lowercase letters, digits, ., _ and -; key:value tags are supported.</p>{result.error && <p role="alert" className="text-xs text-destructive">{result.error}</p>}</div>;
}
