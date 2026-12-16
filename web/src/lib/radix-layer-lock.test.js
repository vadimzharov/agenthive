import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

test("Radix dialog and menu use one dismissable-layer version", async () => {
  const lock = JSON.parse(await readFile(new URL("../../package-lock.json", import.meta.url), "utf8"));
  const versions = new Set(Object.entries(lock.packages || {})
    .filter(([path]) => path.endsWith("node_modules/@radix-ui/react-dismissable-layer"))
    .map(([, pkg]) => pkg.version));
  assert.equal(versions.size, 1, `expected one @radix-ui/react-dismissable-layer version, found ${[...versions].join(", ")}`);
});
