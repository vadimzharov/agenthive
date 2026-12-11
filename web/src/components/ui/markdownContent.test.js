import test from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { renderMarkdownContent } from "./markdownContent.js";

test("Markdown content renders formatting but keeps raw HTML inert", () => {
  const html = renderToStaticMarkup(renderMarkdownContent("<img src=x onerror=alert(1)>\n\n**safe emphasis**"));
  assert.match(html, /&lt;img src=x onerror=alert\(1\)&gt;/);
  assert.doesNotMatch(html, /<img\b/i);
  assert.match(html, /<strong>safe emphasis<\/strong>/);
});
