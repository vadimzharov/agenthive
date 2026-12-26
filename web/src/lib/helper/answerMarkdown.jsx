import React from "react";
import { Copy } from "lucide-react";
import { helperDocsHref, helperInlineParts } from "./answerSafety.js";

function inline(text, key) {
  return helperInlineParts(text).map((part, index) => {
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
    if (part.startsWith("`") && part.endsWith("`")) {
      const code = <code key={itemKey} className="rounded bg-muted px-1 font-mono text-[0.9em]">{part.slice(1, -1)}</code>;
      const href = part.startsWith("`/docs/") ? helperDocsHref(part.slice(1, -1)) : "";
      return href ? <a key={itemKey} href={href} target="_blank" rel="noopener" className="text-accent underline">{code}</a> : code;
    }
    if (part.startsWith("**") && part.endsWith("**")) return <strong key={itemKey}>{inline(part.slice(2, -2), itemKey)}</strong>;
    if (part.length > 2 && part.startsWith("*") && part.endsWith("*") && index % 2) return <em key={itemKey}>{inline(part.slice(1, -1), itemKey)}</em>;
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
  let list = null;
  const renderList = (value, key) => {
    if (!value) return null;
    const Tag = value.type === "ol" ? "ol" : "ul";
    return <Tag key={key} start={value.type === "ol" ? value.start : undefined} className={`${value.type === "ol" ? "list-decimal" : "list-disc"} space-y-1 pl-5`}>{value.items.map((item, i) => <li key={i}>{inline(item.text, `${key}-${i}`)}{item.children?.length > 0 && <ul className="list-disc space-y-1 pl-5">{item.children.map((child, ci) => <li key={ci}>{inline(child, `${key}-${i}-${ci}`)}</li>)}</ul>}</li>)}</Tag>;
  };
  let code = null;
  const flushParagraph = () => { if (paragraph.length) { blocks.push(<p key={`p-${blocks.length}`}>{inline(paragraph.join(" "), `p-${blocks.length}`)}</p>); paragraph = []; } };
  const flushList = () => { if (list?.items.length) blocks.push(renderList(list, `list-${blocks.length}`)); list = null; };
  for (let index = 0; index < lines.length; index += 1) {
    const line = lines[index];
    if (line.trimStart().startsWith("```")) {
      flushParagraph(); flushList();
      if (code === null) code = [];
      else { const source = code.join("\n"); blocks.push(<pre key={`pre-${blocks.length}`} className="relative whitespace-pre-wrap break-words rounded-md bg-muted p-3 pr-20 font-mono text-xs"><code>{source}</code><CopyCode code={source} /></pre>); code = null; }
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
    else if (/^\s*(?:[-*+]|\d+\.)\s+/.test(line)) {
      flushParagraph();
      const match = line.match(/^(\s*)([-*+]|(\d+)\.)\s+(.*)$/);
      const indent = match[1].length;
      const type = match[3] ? "ol" : "ul";
      if (!list || (indent === 0 && list.indent !== 0)) list = { indent, type, start: Number(match[3] || 1), items: [] };
      if (indent > list.indent && list.items.length) {
        const parent = list.items.at(-1);
        parent.children ||= [];
        parent.children.push(match[4]);
      } else {
        list.indent = indent;
        list.items.push({ text: match[4] });
      }
    }
    else if (/^\s*#{1,6}\s+/.test(line)) { flushList(); flushParagraph(); blocks.push(<p key={`h-${blocks.length}`}><strong>{inline(line.replace(/^\s*#{1,6}\s+/, ""), `h-${blocks.length}`)}</strong></p>); }
    else if (!line.trim()) { flushParagraph(); flushList(); }
    else { flushList(); paragraph.push(line.trim()); }
  }
  flushParagraph(); flushList();
  if (code !== null) { const source = code.join("\n"); blocks.push(<pre key={`pre-${blocks.length}`} className="relative whitespace-pre-wrap break-words rounded-md bg-muted p-3 pr-20 font-mono text-xs"><code>{source}</code><CopyCode code={source} /></pre>); }
  return <div className="space-y-3">{blocks}</div>;
}
