import React from "react";
import { Copy } from "lucide-react";
import { helperDocsHref } from "./answerSafety.js";

function inline(text, key) {
  const pattern = /(\[[^\]]+\]\([^\s)]+\)|\/docs\/[A-Za-z0-9_/#?=&%-]+|`[^`]+`|\*\*[^*]+\*\*)/g;
  return text.split(pattern).map((part, index) => {
    const itemKey = `${key}-${index}`;
    const link = part.match(/^\[([^\]]+)\]\(([^\s)]+)\)$/);
    if (link) {
      const href = helperDocsHref(link[2]);
      return href ? <a key={itemKey} href={href} target="_blank" rel="noopener" className="text-accent underline">{link[1]}</a> : part;
    }
    if (part.startsWith("/docs/")) {
      const href = helperDocsHref(part);
      return href ? <a key={itemKey} href={href} target="_blank" rel="noopener" className="text-accent underline">{part}</a> : part;
    }
    if (part.startsWith("`") && part.endsWith("`")) return <code key={itemKey} className="rounded bg-muted px-1 font-mono text-[0.9em]">{part.slice(1, -1)}</code>;
    if (part.startsWith("**") && part.endsWith("**")) return <strong key={itemKey}>{part.slice(2, -2)}</strong>;
    return part;
  });
}

function CopyCode({ code }) {
  const [copied, setCopied] = React.useState(false);
  async function copy() {
    try { await navigator.clipboard.writeText(code); setCopied(true); } catch { setCopied(false); }
  }
  return <button type="button" onClick={copy} className="absolute right-2 top-2 rounded border border-border bg-background px-2 py-1 text-xs"><Copy className="mr-1 inline h-3 w-3" />{copied ? "Copied" : "Copy"}</button>;
}

export function HelperAnswerMarkdown({ children }) {
  const lines = String(children || "").replace(/\r\n?/g, "\n").split("\n");
  const blocks = [];
  let paragraph = [];
  let list = [];
  let code = null;
  const flushParagraph = () => { if (paragraph.length) { blocks.push(<p key={`p-${blocks.length}`}>{inline(paragraph.join(" "), `p-${blocks.length}`)}</p>); paragraph = []; } };
  const flushList = () => { if (list.length) { blocks.push(<ul key={`ul-${blocks.length}`} className="list-disc space-y-1 pl-5">{list.map((item, i) => <li key={i}>{inline(item, `li-${i}`)}</li>)}</ul>); list = []; } };
  for (let index = 0; index < lines.length; index += 1) {
    const line = lines[index];
    if (line.trimStart().startsWith("```")) {
      flushParagraph(); flushList();
      if (code === null) code = [];
      else { const source = code.join("\n"); blocks.push(<pre key={`pre-${blocks.length}`} className="relative overflow-x-auto rounded-md bg-muted p-3 pr-16 font-mono text-xs"><code>{source}</code><CopyCode code={source} /></pre>); code = null; }
    } else if (code !== null) code.push(line);
    else if (line.includes("|") && index + 1 < lines.length && /^\s*\|?\s*:?-{2,}:?\s*(?:\|\s*:?-{2,}:?\s*)*\|?\s*$/.test(lines[index + 1])) {
      flushParagraph(); flushList();
      const cells = (value) => value.trim().replace(/^\||\|$/g, "").split("|").map((cell) => cell.trim());
      const head = cells(line);
      index += 1;
      const rows = [];
      while (index + 1 < lines.length && lines[index + 1].includes("|") && lines[index + 1].trim()) rows.push(cells(lines[++index]));
      blocks.push(<div key={`table-${blocks.length}`} className="max-w-full overflow-x-auto"><table className="min-w-full border-collapse text-left text-sm"><thead><tr>{head.map((cell, i) => <th key={i} className="border border-border px-2 py-1">{inline(cell, `th-${i}`)}</th>)}</tr></thead><tbody>{rows.map((row, ri) => <tr key={ri}>{head.map((_, ci) => <td key={ci} className="border border-border px-2 py-1">{inline(row[ci] || "", `td-${ri}-${ci}`)}</td>)}</tr>)}</tbody></table></div>);
    }
    else if (/^\s*[-*+]\s+/.test(line)) { flushParagraph(); list.push(line.replace(/^\s*[-*+]\s+/, "")); }
    else if (!line.trim()) { flushParagraph(); flushList(); }
    else { flushList(); paragraph.push(line.trim()); }
  }
  flushParagraph(); flushList();
  if (code !== null) { const source = code.join("\n"); blocks.push(<pre key={`pre-${blocks.length}`} className="relative overflow-x-auto rounded-md bg-muted p-3 pr-16 font-mono text-xs"><code>{source}</code><CopyCode code={source} /></pre>); }
  return <div className="space-y-3">{blocks}</div>;
}
