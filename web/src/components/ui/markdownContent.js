import React from "react";

function inline(text, keyPrefix) {
  const parts = text.split(/(`[^`]+`|\*\*[^*]+\*\*)/g);
  return parts.map((part, index) => {
    if (part.startsWith("`") && part.endsWith("`")) return React.createElement("code", { key: `${keyPrefix}-${index}`, className: "rounded bg-muted px-1 py-0.5 font-mono text-[0.9em]" }, part.slice(1, -1));
    if (part.startsWith("**") && part.endsWith("**")) return React.createElement("strong", { key: `${keyPrefix}-${index}` }, part.slice(2, -2));
    return part;
  });
}

// Index of the closing backtick of a code span that opens at `start`, or -1.
// An unclosed backtick is plain text, so it must not hide the pipes after it.
function codeSpanEnd(line, start) {
  return line.indexOf("`", start + 1);
}

function splitTableRow(line) {
  const cells = [];
  let cell = "";
  for (let i = 0; i < line.length; i += 1) {
    const char = line[i];
    if (char === "\\" && line[i + 1] === "|") { cell += "|"; i += 1; continue; }
    if (char === "`") {
      const end = codeSpanEnd(line, i);
      if (end !== -1) { cell += line.slice(i, end + 1); i = end; continue; }
    }
    if (char === "|") { cells.push(cell.trim()); cell = ""; }
    else cell += char;
  }
  cells.push(cell.trim());
  if (line.trimStart().startsWith("|") && cells[0] === "") cells.shift();
  if (line.trimEnd().endsWith("|") && cells[cells.length - 1] === "") cells.pop();
  return cells;
}

function hasTablePipe(line) {
  for (let i = 0; i < line.length; i += 1) {
    if (line[i] === "\\") { i += 1; continue; }
    if (line[i] === "`") {
      const end = codeSpanEnd(line, i);
      if (end !== -1) i = end;
    } else if (line[i] === "|") return true;
  }
  return false;
}

function tableAlignment(cell) {
  const value = cell.trim();
  if (!/^:?-+:?$/.test(value)) return null;
  if (value.startsWith(":") && value.endsWith(":")) return "center";
  if (value.startsWith(":")) return "left";
  if (value.endsWith(":")) return "right";
  return null;
}

function makeTable(header, alignments, rows, key) {
  const renderRow = (cells, tag, rowIndex) => React.createElement("tr", { key: rowIndex },
    ...header.map((_, index) => {
      const Tag = tag;
      const cell = cells[index] || "";
      return React.createElement(Tag, {
        key: index,
        className: "min-w-[5rem] border border-border px-2 py-1 align-top",
        style: alignments[index] ? { textAlign: alignments[index] } : undefined,
      }, inline(cell, `table-${key}-${rowIndex}-${index}`));
    }),
  );
  return React.createElement("div", { key, className: "max-w-full min-w-0 overflow-x-auto" },
    React.createElement("table", { className: "min-w-full border-collapse text-left text-sm" },
      React.createElement("thead", { className: "bg-muted/50 font-semibold" }, renderRow(header, "th", "head")),
      React.createElement("tbody", null, rows.map((row, index) => renderRow(row, "td", index))),
    ),
  );
}

// A small, safe renderer for headings, paragraphs, lists, tables, and code fences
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
  for (let lineIndex = 0; lineIndex < lines.length; lineIndex += 1) {
    const line = lines[lineIndex];
    if (line.trimStart().startsWith("```")) {
      flushParagraph(); flushList();
      if (code === null) code = [];
      else {
        blocks.push(React.createElement("pre", { key: `pre-${blocks.length}`, className: "overflow-x-auto rounded-md bg-muted p-3 font-mono text-xs" }, React.createElement("code", null, code.join("\n"))));
        code = null;
      }
      continue;
    }
    if (code !== null) { code.push(line); continue; }
    const headerCells = hasTablePipe(line) ? splitTableRow(line) : null;
    const separatorCells = lineIndex + 1 < lines.length && hasTablePipe(lines[lineIndex + 1])
      ? splitTableRow(lines[lineIndex + 1]) : null;
    const alignments = separatorCells?.map(tableAlignment);
    if (headerCells?.length && alignments?.length === headerCells.length && alignments.every((alignment, index) => alignment !== null || /^-+$/.test(separatorCells[index]))) {
      flushParagraph(); flushList();
      const rows = [];
      lineIndex += 1;
      while (lineIndex + 1 < lines.length && lines[lineIndex + 1].trim() && hasTablePipe(lines[lineIndex + 1])
        && !/^(#{1,6}\s|[-*+]\s|```)/.test(lines[lineIndex + 1].trimStart())) {
        lineIndex += 1;
        const cells = splitTableRow(lines[lineIndex]);
        rows.push(headerCells.map((_, index) => cells[index] || ""));
      }
      blocks.push(makeTable(headerCells, alignments, rows, `table-${blocks.length}`));
      continue;
    }
    const heading = line.match(/^(#{1,6})\s+(.+)$/);
    const item = line.match(/^\s*[-*+]\s+(.+)$/);
    if (heading) {
      flushParagraph(); flushList();
      const level = heading[1].length;
      blocks.push(React.createElement(`h${level}`, { key: `h-${blocks.length}`, className: "font-semibold" }, inline(heading[2], `h-${blocks.length}`)));
    } else if (item) { flushParagraph(); list.push(item[1]); }
    else if (!line.trim()) { flushParagraph(); flushList(); }
    else { flushList(); paragraph.push(line.trim()); }
  }
  flushParagraph(); flushList();
  if (code !== null) blocks.push(React.createElement("pre", { key: `pre-${blocks.length}`, className: "overflow-x-auto rounded-md bg-muted p-3 font-mono text-xs" }, React.createElement("code", null, code.join("\n"))));
  return React.createElement("div", { className: `space-y-3 ${className}` }, blocks);
}
