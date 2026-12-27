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
//
// After the table the script lists:
//   - Docs links whose page doesn't exist (checked once per page via the server)
//   - Answers that say a section was left out or omitted (informational only)
// The script exits non-zero only when there are missing docs pages.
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

async function ask(item, question = item.question, continueID = "") {
  const started = Date.now();
  const fields = helperPlaceContext(item.place, buildHelperPlaceValues(item.place, item.values))
    .filter((field) => field.value).map(({ label, value }) => ({ label, value }));
  let result = await call("POST", "/api/helper/questions", { place: item.place, docsPage: HELPER_PLACES[item.place].docsPage, fields, question, ...(item.values?.capabilityDocs ? { capabilityDocs: item.values.capabilityDocs } : {}), ...(continueID ? { continue: continueID } : {}) });
  const deadline = Date.now() + 90_000;
  while (!DONE.has(result.status) && Date.now() < deadline) result = { ...result, ...await call("GET", `/api/helper/questions/${encodeURIComponent(result.id)}?wait=10`) };
  return { ...result, seconds: (Date.now() - started) / 1000 };
}

// Collect all /docs/ paths from answers and check them against the server.
// Returns a map of missing pages to the question numbers that reference them.
// Only matches /docs/ paths that are not part of a longer URL (like
// https://kubernetes.io/docs/concepts/).
async function checkDocsLinks(answerLines) {
  const seen = new Set();
  const missing = new Map();
  for (const { answer, rowNum } of answerLines) {
    // Match /docs/ paths with preceding context to detect external URLs.
    // The preceding group captures up to 3 chars before /docs/ so we can
    // check for .TLD patterns (like .io, .com) and scheme: or /.
    const paths = [...answer.matchAll(/(?:^|.{1,3})(\/docs\/[\p{L}\p{N}_-]+(?:\/[\p{L}\p{N}_-]+)*(?:\.md)?\/?)/gu)];
    for (const m of paths) {
      const preceding = m[0].slice(0, m[0].length - m[1].length);
      // Skip if preceded by ., : or / (part of an external URL)
      if (preceding.length > 0) {
        const last = preceding[preceding.length - 1];
        if (last === ':' || last === '/' || preceding.includes('.')) continue;
      }
      let p = m[1];
      // Normalize: strip .md and trailing /
      p = p.replace(/\.md$/, "").replace(/\/$/, "");
      if (p === "/docs") p = "/docs/";
      if (seen.has(p)) {
        // Already seen this page; add the question number if not already listed
        if (missing.has(p)) {
          const nums = missing.get(p);
          if (!nums.includes(rowNum)) nums.push(rowNum);
        }
        continue;
      }
      seen.add(p);
      // Ask the server whether this page exists by trying to fetch it
      try {
        const resp = await fetch(url + p, { headers: { "Accept": "text/markdown" } });
        if (!resp.ok) {
          missing.set(p, [rowNum]);
        }
      } catch {
        missing.set(p, [rowNum]);
      }
    }
  }
  return missing;
}

// Find answers that say a section was left out or omitted.
function findOmittedSections(answerLines) {
  const omitted = [];
  for (const { answer, rowNum } of answerLines) {
    if (/omitted|left out/i.test(answer)) {
      omitted.push(rowNum);
    }
  }
  return omitted;
}

const all = JSON.parse(readFileSync(new URL("./ask-helper-questions.json", import.meta.url), "utf8"));
const questions = all.filter((item) => (!item.role || item.role === role) && (!only || `${item.place} ${item.question}`.includes(only)));
const cell = (text) => String(text).replace(/\|/g, "\\|").replace(/\s+/g, " ");
const rows = [];
const answers = [];
const times = [];
const answerLines = [];
let failed = 0;
let rowNumber = 0;
for (const [index, item] of questions.entries()) {
  rowNumber++;
  let result;
  try { result = await ask(item); } catch (error) { result = { status: error.message, answer: "", seconds: 0 }; }
  const reportRow = (question, response, nested = false) => {
    times.push(response.seconds);
    if (response.status !== "Succeeded") failed += 1;
    const answer = response.answer || "";
    answerLines.push({ answer, rowNum: rowNumber });
    const points = [
      ...question.points.map(({ point, match }) => `${new RegExp(match, "i").test(answer) ? "✓" : "?"} ${point}`),
      ...(question.mustNotMatch || []).map((match) => `${new RegExp(match, "i").test(answer) ? "✗" : "✓"} avoids ${match}`),
    ];
    rows.push(`| ${nested ? "↳" : rowNumber} | ${item.place} | ${cell(question.question)} | ${response.seconds.toFixed(1)} | ${cell(response.status)} | ${cell(points.join("<br>"))} |`);
    return `${nested ? "#### Follow-up: " : `### ${rowNumber}. `}${question.question}\n\n${answer.trim() || "(no answer)"}\n`;
  };
  let answerText = reportRow(item, result);
  console.error(`${rowNumber}/${questions.length} ${result.status}`);
  for (const followUp of item.followUps || []) {
    let continued;
    try { continued = await ask(item, followUp.question, result.id); } catch (error) { continued = { status: error.message, answer: "", seconds: 0 }; }
    answerText += reportRow(followUp, continued, true);
    console.error(`  follow-up ${continued.status}`);
  }
  answers.push(`### ${rowNumber}. ${item.question}\n\n${item.place}\n\n${answerText}\n`);
}

// Check docs links and omitted sections
const missingPages = await checkDocsLinks(answerLines);
const omittedSections = findOmittedSections(answerLines);

const sorted = [...times].sort((a, b) => a - b);
const median = sorted.length ? (sorted.length % 2 ? sorted[(sorted.length - 1) / 2] : (sorted[sorted.length / 2 - 1] + sorted[sorted.length / 2]) / 2) : 0;
const slowest = sorted.at(-1) || 0;

let extra = "";
if (missingPages.size > 0) {
  const lines = [...missingPages.entries()].map(([page, nums]) => `- ${page} (question ${nums.join(", ")})`);
  extra += `## Missing docs pages\n\n${lines.join("\n")}\n\n`;
  failed += 1;
}
if (omittedSections.length > 0) {
  extra += `## Omitted sections\n\n- Question ${omittedSections.join(", ")}\n\n`;
  // Omitted sections can be part of a correct answer; only list them, don't fail.
}

console.log(`| # | Place | Question | Seconds | Result | Expected points |\n|---|---|---|---:|---|---|\n${rows.join("\n")}\n\nMedian: ${median.toFixed(1)} seconds. Slowest: ${slowest.toFixed(1)} seconds.\n\n${extra}## Answers\n\n${answers.join("\n")}`);
if (questions.length < all.length) console.error(`${all.length - questions.length} questions skipped (other role or --only)`);
process.exitCode = failed ? 1 : 0;
