#!/usr/bin/env node
// Asks a real helper the questions in ask-helper-questions.json, one at a time,
// and prints a Markdown report. The page context is built with the UI's own code.
//
//   node hack/ask-helper-questions.mjs --url http://localhost:8080 [--role admin|user] [--only <text>]
//
// With sign-in enabled, put the browser's session cookie ("name=value") in
// AGENTHIVE_COOKIE. --role says whose session that is: questions for the other
// role are skipped. A person judges the answers. "?" only means that the
// expected words weren't found.
import { readFileSync } from "node:fs";
import { helperPlaceContext, HELPER_PLACES } from "../web/src/lib/docsLinks.js";
import { buildHelperPlaceValues } from "../web/src/lib/helper/context.js";

const args = process.argv.slice(2);
const option = (name, fallback) => { const i = args.indexOf(`--${name}`); return i < 0 ? fallback : args[i + 1]; };
const url = option("url", "").replace(/\/$/, "");
const role = option("role", "admin");
const only = option("only", "");
if (!url || !["admin", "user"].includes(role)) {
  console.error("Usage: node hack/ask-helper-questions.mjs --url URL [--role admin|user] [--only TEXT]");
  process.exit(2);
}
const headers = { "Content-Type": "application/json", ...(process.env.AGENTHIVE_COOKIE ? { Cookie: process.env.AGENTHIVE_COOKIE } : {}) };
const DONE = new Set(["Succeeded", "Failed", "Cancelled", "TimedOut"]);

async function call(method, path, body) {
  const response = await fetch(url + path, { method, headers, body: body && JSON.stringify(body) });
  const text = await response.text();
  if (!response.ok) throw new Error(`HTTP ${response.status}: ${text.slice(0, 200)}`);
  return JSON.parse(text);
}

async function ask(item) {
  const fields = helperPlaceContext(item.place, buildHelperPlaceValues(item.place, item.values))
    .filter((field) => field.value).map(({ label, value }) => ({ label, value }));
  let result = await call("POST", "/api/helper/questions", { place: item.place, docsPage: HELPER_PLACES[item.place].docsPage, fields, question: item.question });
  const deadline = Date.now() + 90_000;
  while (!DONE.has(result.status) && Date.now() < deadline) result = { ...result, ...await call("GET", `/api/helper/questions/${encodeURIComponent(result.id)}?wait=10`) };
  return result;
}

const all = JSON.parse(readFileSync(new URL("./ask-helper-questions.json", import.meta.url), "utf8"));
const questions = all.filter((item) => (!item.role || item.role === role) && (!only || `${item.place} ${item.question}`.includes(only)));
const cell = (text) => String(text).replace(/\|/g, "\\|").replace(/\s+/g, " ");
const rows = [];
const answers = [];
let failed = 0;
for (const [index, item] of questions.entries()) {
  const started = Date.now();
  let status, answer = "";
  try { const result = await ask(item); status = result.status; answer = result.answer || ""; } catch (error) { status = error.message; }
  if (status !== "Succeeded") failed += 1;
  const points = item.points.map(({ point, match }) => `${new RegExp(match, "i").test(answer) ? "✓" : "?"} ${point}`);
  rows.push(`| ${index + 1} | ${item.place} | ${cell(item.question)} | ${Math.round((Date.now() - started) / 1000)} | ${cell(status)} | ${cell(points.join("<br>"))} |`);
  answers.push(`### ${index + 1}. ${item.question}\n\n${item.place}\n\n${answer.trim() || "(no answer)"}\n`);
  console.error(`${index + 1}/${questions.length} ${status}`);
}
console.log(`| # | Place | Question | Seconds | Result | Expected points |\n|---|---|---|---:|---|---|\n${rows.join("\n")}\n\n## Answers\n\n${answers.join("\n")}`);
if (questions.length < all.length) console.error(`${all.length - questions.length} questions skipped (other role or --only)`);
process.exitCode = failed ? 1 : 0;
