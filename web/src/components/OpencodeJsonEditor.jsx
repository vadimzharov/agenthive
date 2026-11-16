import React, { useMemo } from "react";
import { CheckCircle2, CircleAlert, Braces, RotateCcw } from "lucide-react";
import { Textarea } from "./ui/input";
import { Button } from "./ui/button";

// validateOpencodeJson mirrors the backend's validateOpencodeConfigJSON:
// empty is fine (no custom config), anything else must parse as a JSON
// object. Returns null when valid, or { message, line, column }.
export function validateOpencodeJson(text) {
  if (!text || !text.trim()) return null;
  try {
    const value = JSON.parse(text);
    if (value === null || typeof value !== "object" || Array.isArray(value)) {
      return { message: "opencode.json must be a JSON object ({ ... })", line: null, column: null };
    }
    return null;
  } catch (err) {
    // The position is shown separately, so drop the browser's own
    // " in JSON at position 11 (line 2 column 10)" tail.
    const message = err.message.replace(/\s*(in JSON\s*)?at (position \d+|line \d+ column \d+).*$/i, "");
    return { message: message || err.message, ...errorPosition(text, err.message) };
  }
}

// Browsers word JSON.parse errors differently: V8 says "... at position
// 17" (newer versions add "(line 2 column 5)"), Firefox says "at line 2
// column 5". Read whichever is there.
function errorPosition(text, message) {
  const lc = /line (\d+) column (\d+)/i.exec(message);
  if (lc) return { line: Number(lc[1]), column: Number(lc[2]) };
  const pos = /position (\d+)/i.exec(message);
  if (pos) {
    const before = text.slice(0, Number(pos[1]));
    const lines = before.split("\n");
    return { line: lines.length, column: lines[lines.length - 1].length + 1 };
  }
  return { line: null, column: null };
}

export function OpencodeJsonEditor({ value, onChange, original, managedKeys }) {
  const error = useMemo(() => validateOpencodeJson(value), [value]);
  const dirty = value !== original;
  const lineCount = value ? value.split("\n").length : 1;

  function format() {
    if (error || !value.trim()) return;
    onChange(JSON.stringify(JSON.parse(value), null, 2));
  }

  return (
    <div>
      <div className="flex items-center gap-2 mb-2">
        <Button type="button" size="sm" variant="secondary" onClick={format} disabled={!!error || !value.trim()}>
          <Braces className="h-3.5 w-3.5" /> Format
        </Button>
        <Button type="button" size="sm" variant="secondary" onClick={() => onChange(original)} disabled={!dirty}>
          <RotateCcw className="h-3.5 w-3.5" /> Revert
        </Button>
        <span className="ml-auto text-xs text-muted-foreground">
          {lineCount} line{lineCount === 1 ? "" : "s"}
          {dirty ? " · modified" : ""}
        </span>
      </div>
      <Textarea
        aria-label="opencode.json"
        aria-invalid={!!error}
        rows={Math.min(Math.max(lineCount + 1, 14), 30)}
        spellCheck={false}
        autoCapitalize="off"
        autoCorrect="off"
        placeholder="{}"
        className={`resize-y leading-5 text-xs whitespace-pre ${error ? "border-destructive focus-visible:ring-destructive/40" : ""}`}
        wrap="off"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          // Tab indents instead of leaving the field -- it's a code editor.
          if (e.key === "Tab" && !e.shiftKey) {
            e.preventDefault();
            const el = e.target;
            const { selectionStart: start, selectionEnd: end } = el;
            const next = value.slice(0, start) + "  " + value.slice(end);
            onChange(next);
            requestAnimationFrame(() => el.setSelectionRange(start + 2, start + 2));
          }
        }}
      />
      <div className="mt-1.5 min-h-5 text-xs" aria-live="polite">
        {error ? (
          <span className="flex items-start gap-1.5 text-destructive">
            <CircleAlert className="h-3.5 w-3.5 shrink-0 mt-px" />
            <span>
              Invalid JSON{error.line ? ` at line ${error.line}, column ${error.column}` : ""}: {error.message}
            </span>
          </span>
        ) : value.trim() ? (
          <span className="flex items-center gap-1.5 text-emerald-500">
            <CheckCircle2 className="h-3.5 w-3.5" /> Valid JSON
          </span>
        ) : (
          <span className="text-muted-foreground">Empty -- no custom opencode.json (LLM provider settings still apply).</span>
        )}
      </div>
      {managedKeys.length > 0 && (
        <p className="mt-2 text-xs leading-relaxed text-muted-foreground">
          Managed by the <span className="font-medium">LLM provider</span> section:{" "}
          {managedKeys.map((k, i) => (
            <React.Fragment key={k.key}>
              {i > 0 ? ", " : ""}
              <code>{k.key}</code> ({k.note})
            </React.Fragment>
          ))}
          .
        </p>
      )}
    </div>
  );
}
