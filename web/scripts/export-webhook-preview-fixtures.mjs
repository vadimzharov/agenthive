import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { WEBHOOK_PRESETS } from "../src/lib/webhookPresets.js";

const here = path.dirname(fileURLToPath(import.meta.url));
const output = path.resolve(here, "../../internal/apiserver/testdata/webhook-presets.json");
const fixtures = Object.entries(WEBHOOK_PRESETS).map(([key, preset]) => ({
  key,
  spec: {
    auth: preset.auth,
    filters: preset.filters,
    variables: preset.variables,
    prompt: preset.prompt || "Review this event.",
  },
  sample: Object.values(preset.samples)[0],
}));
const contents = `${JSON.stringify(fixtures, null, 2)}\n`;
if (process.argv.includes("--check")) {
  if (!fs.existsSync(output) || fs.readFileSync(output, "utf8") !== contents) {
    console.error("webhook preview fixture is stale; run node web/scripts/export-webhook-preview-fixtures.mjs");
    process.exit(1);
  }
} else {
  fs.writeFileSync(output, contents);
}
