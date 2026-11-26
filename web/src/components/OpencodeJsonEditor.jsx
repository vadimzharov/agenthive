import React, { useMemo } from "react";
import { CheckCircle2, CircleAlert, Braces, RotateCcw, TriangleAlert } from "lucide-react";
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

// regeneratedOpencodeKeys mirrors the backend's opencodeConfigRegenerated
// (internal/instances/opencode_config.go, issue #128): which keys in the
// editor the LLM provider section will overwrite or remove on save.
// AgentHive owns provider.llm's npm, name, options.baseURL,
// options.apiKey and the set of model IDs (exactly llmModels); everything
// else in the block is kept. A key the editor holds unchanged from the
// original (effective) file isn't reported -- that's a stale copy of a
// generated value, not an edit. Returns [{ path, note }].
export function regeneratedOpencodeKeys(text, original, llmBaseUrl, llmModels) {
  if (!llmBaseUrl || !text || !text.trim()) return [];
  let submitted;
  try {
    submitted = JSON.parse(text);
  } catch {
    return [];
  }
  if (submitted === null || typeof submitted !== "object" || Array.isArray(submitted)) return [];
  let previous = null;
  try {
    previous = original && original.trim() ? JSON.parse(original) : null;
  } catch {
    previous = null;
  }

  const isObj = (v) => v !== null && typeof v === "object" && !Array.isArray(v);
  const lookup = (root, path) => {
    let cur = root;
    for (const k of path) {
      if (!isObj(cur) || !Object.prototype.hasOwnProperty.call(cur, k)) return { found: false };
      cur = cur[k];
    }
    return { found: true, value: cur };
  };
  const same = (a, b) => JSON.stringify(sortKeys(a)) === JSON.stringify(sortKeys(b));
  const models = [...new Set(llmModels.filter(Boolean))];
  const out = [];
  const add = (path, note) => {
    const prev = lookup(previous, path);
    const cur = lookup(submitted, path);
    if (prev.found && same(prev.value, cur.value)) return;
    out.push({ path: path.join("."), note });
  };

  const provider = submitted.provider;
  if (provider === undefined) return out;
  if (!isObj(provider)) {
    add(["provider"], "must be an object; replaced");
    return out;
  }
  if (Object.prototype.hasOwnProperty.call(provider, "litellm")) {
    add(["provider", "litellm"], "old name of provider.llm; removed");
  }
  const block = provider.llm;
  if (block === undefined) return out;
  const p = (...k) => ["provider", "llm", ...k];
  if (!isObj(block)) {
    add(p(), "must be an object; regenerated");
    return out;
  }
  const owned = (obj, key, value, path) => {
    if (Object.prototype.hasOwnProperty.call(obj, key) && !same(obj[key], value)) {
      add(path, `regenerated as ${JSON.stringify(value)}`);
    }
  };
  owned(block, "npm", "@ai-sdk/openai-compatible", p("npm"));
  owned(block, "name", "LLM gateway", p("name"));
  if (block.options !== undefined) {
    if (!isObj(block.options)) {
      add(p("options"), "must be an object; regenerated");
    } else {
      owned(block.options, "baseURL", llmBaseUrl, p("options", "baseURL"));
      owned(block.options, "apiKey", "{env:LLM_API_KEY}", p("options", "apiKey"));
    }
  }
  if (block.models !== undefined) {
    if (!isObj(block.models)) {
      add(p("models"), "must be an object; regenerated");
    } else {
      for (const id of models) {
        if (block.models[id] !== undefined && !isObj(block.models[id])) {
          add(p("models", id), "must be an object; reset to {}");
        }
      }
      for (const id of Object.keys(block.models).sort()) {
        if (!models.includes(id)) add(p("models", id), "not in the LLM gateway's model list; removed");
      }
    }
  }
  return out;
}

function sortKeys(v) {
  if (Array.isArray(v)) return v.map(sortKeys);
  if (v !== null && typeof v === "object") {
    return Object.fromEntries(Object.keys(v).sort().map((k) => [k, sortKeys(v[k])]));
  }
  return v;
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

export function OpencodeJsonEditor({ value, onChange, original, managedKeys, regenerated = [] }) {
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
          <span className="text-muted-foreground">Empty -- no custom opencode.json (LLM gateway settings still apply).</span>
        )}
      </div>
      {regenerated.length > 0 && (
        <div
          role="status"
          className="mt-2 rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs leading-relaxed text-amber-700 dark:text-amber-300"
        >
          <p className="flex items-center gap-1.5 font-medium">
            <TriangleAlert className="h-3.5 w-3.5 shrink-0" />
            These keys are managed by the LLM gateway (Agent step) and won't be saved as typed:
          </p>
          <ul className="mt-1 ml-5 list-disc">
            {regenerated.map((r) => (
              <li key={r.path}>
                <code>{r.path}</code>: {r.note}
              </li>
            ))}
          </ul>
        </div>
      )}
      {managedKeys.length > 0 && (
        <p className="mt-2 text-xs leading-relaxed text-muted-foreground">
          Managed by the <span className="font-medium">LLM gateway (Agent step)</span>:{' '}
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
