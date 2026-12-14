import { test, describe } from "node:test";
import assert from "node:assert";
import { WEBHOOK_PRESETS } from "./webhookPresets.js";

const AUTH_TYPES = ["hmac-sha256", "standard-webhooks", "token"];

describe("webhook presets", () => {
  for (const [key, preset] of Object.entries(WEBHOOK_PRESETS)) {
    test(`${key}: has valid auth type`, () => {
      assert.ok(AUTH_TYPES.includes(preset.auth.type), `${key}.auth.type must be one of ${AUTH_TYPES.join(", ")}`);
    });

    test(`${key}: auth has required fields`, () => {
      assert.ok(preset.auth.type, `${key}.auth.type is required`);
      if (preset.auth.type !== "standard-webhooks") {
        assert.ok(preset.auth.header, `${key}.auth.header is required`);
      }
    });

    test(`${key}: authorFilterIndex is within bounds or null`, () => {
      if (preset.authorFilterIndex === null) return;
      assert.ok(
        typeof preset.authorFilterIndex === "number" &&
          preset.authorFilterIndex >= 0 &&
          preset.authorFilterIndex < preset.filters.length,
        `${key}.authorFilterIndex (${preset.authorFilterIndex}) must be within filters length (${preset.filters.length})`
      );
    });

    test(`${key}: each filter has exactly one of header or path`, () => {
      for (let i = 0; i < preset.filters.length; i++) {
        const f = preset.filters[i];
        const hasHeader = f.header !== undefined && f.header !== "";
        const hasPath = f.path !== undefined && f.path !== "";
        assert.ok(
          (hasHeader && !hasPath) || (!hasHeader && hasPath),
          `${key}.filters[${i}] must have exactly one of header or path`
        );
      }
    });

    test(`${key}: each filter has exactly one of in or notIn`, () => {
      for (let i = 0; i < preset.filters.length; i++) {
        const f = preset.filters[i];
        const hasIn = Array.isArray(f.in) && f.in.length > 0;
        const hasNotIn = Array.isArray(f.notIn) && f.notIn.length > 0;
        assert.ok(
          (hasIn && !hasNotIn) || (!hasIn && hasNotIn),
          `${key}.filters[${i}] must have exactly one of in or notIn`
        );
      }
    });

    test(`${key}: each variable has a valid type`, () => {
      const validTypes = ["number", "choice", "pattern"];
      for (const [name, v] of Object.entries(preset.variables)) {
        assert.ok(
          validTypes.includes(v.type),
          `${key}.variables.${name}.type must be one of ${validTypes.join(", ")}`
        );
        assert.ok(v.path, `${key}.variables.${name}.path is required`);
      }
    });

    test(`${key}: sample payloads are valid JSON objects`, () => {
      for (const [name, sample] of Object.entries(preset.samples)) {
        assert.ok(
          typeof sample === "object" && sample !== null && !Array.isArray(sample),
          `${key}.samples.${name} must be a JSON object`
        );
      }
    });

    test(`${key}: filter paths reference fields present in samples`, () => {
      for (const filter of preset.filters) {
        if (filter.header) continue;
        // Check that at least one sample has this path
        let found = false;
        for (const sample of Object.values(preset.samples)) {
          if (resolvePath(sample, filter.path) !== undefined) {
            found = true;
            break;
          }
        }
        assert.ok(
          found,
          `${key}: filter path "${filter.path}" not found in any sample`
        );
      }
    });

    test(`${key}: variable paths reference fields present in samples`, () => {
      for (const [name, v] of Object.entries(preset.variables)) {
        let found = false;
        for (const sample of Object.values(preset.samples)) {
          if (resolvePath(sample, v.path) !== undefined) {
            found = true;
            break;
          }
        }
        assert.ok(
          found,
          `${key}: variable ${name} path "${v.path}" not found in any sample`
        );
      }
    });

    test(`${key}: duplicates config is valid`, () => {
      if (preset.duplicates === null) return;
      const d = preset.duplicates;
      const hasHeader = d.header !== undefined && d.header !== "";
      const hasPath = d.path !== undefined && d.path !== "";
      assert.ok(
        (hasHeader && !hasPath) || (!hasHeader && hasPath),
        `${key}.duplicates must have exactly one of header or path`
      );
      assert.ok(d.window, `${key}.duplicates.window is required`);
      assert.notEqual(d.header?.toLowerCase(), preset.auth.header?.toLowerCase(), `${key} must not deduplicate by its auth header`);
      assert.notEqual(d.header?.toLowerCase(), "authorization", `${key} must not deduplicate by Authorization`);
    });
  }
});

// Minimal path resolver for test validation (mirrors server-side logic)
function resolvePath(obj, path) {
  const steps = path.split(".");
  let current = obj;
  for (const step of steps) {
    if (current === undefined || current === null) return undefined;
    const match = step.match(/^\[(\d+|\*)\]$/);
    if (match) {
      if (match[1] === "*") return undefined; // wildcard not supported in vars
      const idx = parseInt(match[1], 10);
      current = Array.isArray(current) ? current[idx] : undefined;
    } else {
      current = current[step];
    }
  }
  return current;
}
