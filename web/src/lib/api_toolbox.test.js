// Tests for the harness-tool-images API functions with ETag support (issue #1355).
// Uses a fake fetch to verify headers are sent and ETags are handled correctly.

import test, { describe } from "node:test";
import assert from "node:assert/strict";

// ---------- Helpers ----------

function makeFakeFetch(responses) {
  let callIndex = 0;
  return async (url, options) => {
    const handler = responses[callIndex++];
    return handler(url, options);
  };
}

function okJSON(body, headers = {}) {
  return {
    ok: true,
    status: 200,
    headers: new Headers(headers),
    text: async () => JSON.stringify(body),
    json: async () => body,
  };
}

function errJSON(status, error) {
  return {
    ok: false,
    status,
    statusText: status === 412 ? "Precondition Failed" : "Bad Request",
    headers: new Headers(),
    json: async () => ({ error }),
  };
}

// ---------- Tests: ETag API functions ----------

describe("harness-tool-images ETag API", () => {
  test("getHarnessToolImagesWithETag returns images and ETag", async () => {
    const images = [{ id: "a", name: "Default", repository: "r", tag: "v1", isDefault: true }];
    const etag = '"abc123"';
    globalThis.fetch = makeFakeFetch([
      () => okJSON(images, { "ETag": etag }),
    ]);

    const { api } = await import("./api.js");
    const result = await api.getHarnessToolImagesWithETag();
    assert.deepStrictEqual(result.images, images);
    assert.equal(result.etag, etag);
  });

  test("setHarnessToolImagesWithETag sends If-Match and returns new ETag", async () => {
    const images = [{ id: "a", name: "Default", repository: "r", tag: "v1", isDefault: true }];
    const oldETag = '"old"';
    const newETag = '"new"';
    let receivedHeaders = null;

    globalThis.fetch = makeFakeFetch([
      async (url, options) => {
        receivedHeaders = options.headers;
        return okJSON(images, { "ETag": newETag });
      },
    ]);

    const { api } = await import("./api.js");
    const result = await api.setHarnessToolImagesWithETag(images, oldETag);
    // Headers may be a Headers object or plain object depending on the path.
    const ifMatch = typeof receivedHeaders.get === "function"
      ? receivedHeaders.get("If-Match")
      : receivedHeaders["If-Match"];
    assert.equal(ifMatch, oldETag);
    assert.deepStrictEqual(result.images, images);
    assert.equal(result.etag, newETag);
  });

  test("setHarnessToolImagesWithETag omits If-Match when etag is empty", async () => {
    let receivedHeaders = null;

    globalThis.fetch = makeFakeFetch([
      async (url, options) => {
        receivedHeaders = options.headers;
        return okJSON([], {});
      },
    ]);

    const { api } = await import("./api.js");
    await api.setHarnessToolImagesWithETag([], "");
    const ifMatch = typeof receivedHeaders.get === "function"
      ? receivedHeaders.get("If-Match")
      : receivedHeaders["If-Match"];
    assert.equal(ifMatch, null);
  });

  test("setHarnessToolImagesWithETag throws on 412", async () => {
    globalThis.fetch = makeFakeFetch([
      () => errJSON(412, "catalog changed"),
    ]);

    const { api } = await import("./api.js");
    try {
      await api.setHarnessToolImagesWithETag([], '"old"');
      assert.fail("should have thrown");
    } catch (err) {
      assert.equal(err.status, 412);
    }
  });
});
