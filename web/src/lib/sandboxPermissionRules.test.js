import test from "node:test";
import assert from "node:assert/strict";
import { formatPermissionRule, parsePermissionRule } from "./sandboxPermissionRules.js";

test("permission rule formatting names the core group and unrestricted resource names", () => {
  assert.deepEqual(formatPermissionRule({
    apiGroups: ["", "apps"], resources: ["pods", "deployments"], verbs: ["get", "list"],
  }), {
    apiGroups: "core, apps", resources: "pods, deployments", verbs: "get, list", resourceNames: "any",
  });
});

test("permission rule parsing trims comma-separated values and maps core to the empty group", () => {
  assert.deepEqual(parsePermissionRule({
    apiGroups: " core, apps ", resources: "pods, deployments", verbs: "get, list", resourceNames: " pod-a, pod-b ",
  }), {
    apiGroups: ["", "apps"], resources: ["pods", "deployments"], verbs: ["get", "list"], resourceNames: ["pod-a", "pod-b"],
  });
});

test("empty optional permission fields are omitted from API rules", () => {
  assert.deepEqual(parsePermissionRule({ apiGroups: "core", resources: "pods", verbs: "get", resourceNames: " " }), {
    apiGroups: [""], resources: ["pods"], verbs: ["get"],
  });
});
