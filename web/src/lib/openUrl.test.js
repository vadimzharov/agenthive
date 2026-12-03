import { describe, it } from "node:test";
import assert from "node:assert";
import { validateOpenUrl } from "./openUrl.js";

describe("validateOpenUrl", () => {
  it("accepts http URLs", () => {
    assert.strictEqual(validateOpenUrl("http://example.com"), "http://example.com");
  });

  it("accepts https URLs", () => {
    assert.strictEqual(validateOpenUrl("https://example.com/path?q=1"), "https://example.com/path?q=1");
  });

  it("accepts URLs with ports", () => {
    assert.strictEqual(validateOpenUrl("http://localhost:3000"), "http://localhost:3000");
  });

  it("rejects javascript: scheme", () => {
    assert.strictEqual(validateOpenUrl("javascript:alert(1)"), null);
  });

  it("rejects data: scheme", () => {
    assert.strictEqual(validateOpenUrl("data:text/html,<h1>hi</h1>"), null);
  });

  it("rejects file: scheme", () => {
    assert.strictEqual(validateOpenUrl("file:///etc/passwd"), null);
  });

  it("rejects vbscript: scheme", () => {
    assert.strictEqual(validateOpenUrl("vbscript:msgbox(1)"), null);
  });

  it("rejects URLs with username credentials", () => {
    assert.strictEqual(validateOpenUrl("http://user@example.com"), null);
  });

  it("rejects URLs with user:pass credentials", () => {
    assert.strictEqual(validateOpenUrl("http://user:pass@example.com"), null);
  });

  it("rejects URLs over 2048 characters", () => {
    const long = "http://example.com/" + "a".repeat(2050);
    assert.strictEqual(validateOpenUrl(long), null);
  });

  it("accepts URLs just under the length limit", () => {
    const short = "http://example.com/" + "a".repeat(100);
    assert.strictEqual(validateOpenUrl(short), short);
  });

  it("rejects garbage that is not a URL", () => {
    assert.strictEqual(validateOpenUrl("not a url at all"), null);
  });

  it("rejects empty string", () => {
    assert.strictEqual(validateOpenUrl(""), null);
  });

  it("rejects non-string input", () => {
    assert.strictEqual(validateOpenUrl(42), null);
    assert.strictEqual(validateOpenUrl(null), null);
    assert.strictEqual(validateOpenUrl(undefined), null);
  });
});
