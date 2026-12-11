import React from "react";

function inline(text, keyPrefix) {
  const parts = text.split(/(`[^`]+`|\*\*[^*]+\*\*)/g);
  return parts.map((part, index) => {
    if (part.startsWith("`") && part.endsWith("`")) return React.createElement("code", { key: `${keyPrefix}-${index}`, className: "rounded bg-muted px-1 py-0.5 font-mono text-[0.9em]" }, part.slice(1, -1));
    if (part.startsWith("**") && part.endsWith("**")) return React.createElement("strong", { key: `${keyPrefix}-${index}` }, part.slice(2, -2));
    return part;
  });
}

// A small, safe renderer for the headings, paragraphs, lists, and code fences
// used in capability descriptions, skill bodies and task handoffs. Raw HTML
// stays text because the renderer only creates elements from recognized syntax.
export function renderMarkdownContent(children, className = "") {
  const lines = String(children || "").replace(/\r\n?/g, "\n").split("\n");
  const blocks = [];
  let paragraph = [];
  let list = [];
  let code = null;
  const flushParagraph = () => {
    if (!paragraph.length) return;
    blocks.push(React.createElement("p", { key: `p-${blocks.length}` }, inline(paragraph.join(" "), `p-${blocks.length}`)));
    paragraph = [];
  };
  const flushList = () => {
    if (!list.length) return;
    const items = list.map((item, index) => React.createElement("li", { key: index }, inline(item, `li-${blocks.length}-${index}`)));
    blocks.push(React.createElement("ul", { key: `ul-${blocks.length}`, className: "list-disc space-y-1 pl-5" }, items));
    list = [];
  };
  lines.forEach((line) => {
    if (line.trimStart().startsWith("```")) {
      flushParagraph(); flushList();
      if (code === null) code = [];
      else {
        blocks.push(React.createElement("pre", { key: `pre-${blocks.length}`, className: "overflow-x-auto rounded-md bg-muted p-3 font-mono text-xs" }, React.createElement("code", null, code.join("\n"))));
        code = null;
      }
      return;
    }
    if (code !== null) { code.push(line); return; }
    const heading = line.match(/^(#{1,6})\s+(.+)$/);
    const item = line.match(/^\s*[-*+]\s+(.+)$/);
    if (heading) {
      flushParagraph(); flushList();
      const level = heading[1].length;
      blocks.push(React.createElement(`h${level}`, { key: `h-${blocks.length}`, className: "font-semibold" }, inline(heading[2], `h-${blocks.length}`)));
    } else if (item) { flushParagraph(); list.push(item[1]); }
    else if (!line.trim()) { flushParagraph(); flushList(); }
    else { flushList(); paragraph.push(line.trim()); }
  });
  flushParagraph(); flushList();
  if (code !== null) blocks.push(React.createElement("pre", { key: `pre-${blocks.length}`, className: "overflow-x-auto rounded-md bg-muted p-3 font-mono text-xs" }, React.createElement("code", null, code.join("\n"))));
  return React.createElement("div", { className: `space-y-3 ${className}` }, blocks);
}
