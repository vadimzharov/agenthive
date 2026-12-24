import assert from "node:assert/strict";
import { missingEnvCredentialKeys, requiredEnvCredentialKeys } from "./requiredEnvKeys.js";

const catalog = [{ id: "telegram", requires: { envCredentialKeys: ["TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID"] } }];
const selected = { telegram: {} };
const required = requiredEnvCredentialKeys(selected, catalog);
assert.deepEqual(required.map(({ key }) => key), ["TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID"]);
assert.deepEqual(missingEnvCredentialKeys(required, ["a"], [{ id: "a", kind: "env", envKeys: ["TELEGRAM_BOT_TOKEN"] }]).map(({ key }) => key), ["TELEGRAM_CHAT_ID"]);
assert.deepEqual(missingEnvCredentialKeys(required, ["a"], [{ id: "a", kind: "env", envKeys: null }]), []);
assert.deepEqual(missingEnvCredentialKeys(required, ["a", "b"], [
  { id: "a", kind: "env", envKeys: ["TELEGRAM_BOT_TOKEN"] },
  { id: "b", kind: "env", envKeys: null },
]), []);
assert.deepEqual(missingEnvCredentialKeys(required, ["a", "b"], [
  { id: "a", kind: "env", envKeys: ["TELEGRAM_BOT_TOKEN"] },
  { id: "b", kind: "env", envKeys: ["TELEGRAM_CHAT_ID"] },
]), []);
assert.deepEqual(missingEnvCredentialKeys(required, ["a"], [{ id: "a", kind: "registry", envKeys: ["TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID"] }]), required);
assert.deepEqual(missingEnvCredentialKeys(required, [], [{ id: "a", kind: "env", envKeys: ["TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID"] }]), required);
