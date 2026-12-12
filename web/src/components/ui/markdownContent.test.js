import test from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { renderMarkdownContent } from "./markdownContent.js";

function render(markdown) {
  return renderToStaticMarkup(renderMarkdownContent(markdown));
}

test("Markdown content renders formatting but keeps raw HTML inert", () => {
  const html = render("<img src=x onerror=alert(1)>\n\n**safe emphasis**");
  assert.match(html, /&lt;img src=x onerror=alert\(1\)&gt;/);
  assert.doesNotMatch(html, /<img\b/i);
  assert.match(html, /<strong>safe emphasis<\/strong>/);
});

test("short separator dashes are valid and an unclosed backtick doesn't swallow the row", () => {
  const html = render("| A | B |\n|-|--|\n| use ` here | second |");
  assert.match(html, /<td[^>]*>use ` here<\/td><td[^>]*>second<\/td>/);
});

test("tables require a matching separator row and otherwise remain paragraphs", () => {
  assert.match(render("| only header |\nplain text"), /<p>\| only header \| plain text<\/p>/);
  assert.match(render("a | b\n---"), /<p>a \| b ---<\/p>/);
  assert.match(render("a | b\n--- | --- | ---"), /<p>a \| b --- \| --- \| ---<\/p>/);
});

test("leading and trailing pipes are optional; escaped and code pipes stay in their cells", () => {
  const html = render("plain | escaped\\|pipe | `inline|code`\n--- | --- | ---\nvalue | more | done");
  assert.match(html, /<table/);
  assert.match(html, /escaped\|pipe/);
  assert.match(html, /<code class="[^"]*">inline\|code<\/code>/);
  assert.match(html, /<td[^>]*>done<\/td>/);
  assert.doesNotMatch(html, /<td[^>]*>code<\/td>/);
});

test("tables pad short rows and drop extra cells", () => {
  const html = render("| A | B |\n| --- | --- |\n| one |\n| x | y | z |");
  assert.match(html, /<td[^>]*>one<\/td><td[^>]*><\/td>/);
  assert.match(html, /<td[^>]*>x<\/td><td[^>]*>y<\/td>/);
  assert.doesNotMatch(html, />z</);
});

test("separator colons set left, center and right alignment", () => {
  const html = render("A | B | C\n:--- | :---: | ---:\nx | y | z");
  assert.match(html, /text-align:left/);
  assert.match(html, /text-align:center/);
  assert.match(html, /text-align:right/);
});

test("cells use inline formatting and raw HTML remains text", () => {
  const html = render("Name | Detail\n--- | ---\n**bold** | <img src=x>");
  assert.match(html, /<strong>bold<\/strong>/);
  assert.match(html, /&lt;img src=x&gt;/);
  assert.doesNotMatch(html, /<img/);
});

test("table width is contained in its own horizontal scrolling wrapper", () => {
  const html = render("A | B\n--- | ---\nx | y");
  assert.match(html, /class="max-w-full min-w-0 overflow-x-auto"><table class="min-w-full/);
});

test("tables end at blank lines and block starts", () => {
  const blank = render("A | B\n--- | ---\nx | y\n\nAfter");
  assert.match(blank, /<\/table><\/div><p>After<\/p>/);
  const block = render("A | B\n--- | ---\nx | y\n## Heading | next");
  assert.match(block, /<\/table><\/div><h2[^>]*>Heading \| next<\/h2>/);
});

test("pipe tables inside fenced code remain code", () => {
  const html = render("```md\nA | B\n--- | ---\n```\n\nA | B\n--- | ---\nx | y");
  assert.match(html, /<pre[^>]*><code>A \| B\n--- \| ---<\/code><\/pre>/);
  assert.equal((html.match(/<table/g) || []).length, 1);
});
