// Webhook presets: data that fills in the create/edit form.
// Each preset is validated by webhookPresets.test.js.
//
// Auth and filter conventions follow each vendor's documentation:
//
//   GitHub: https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries
//   GitLab: https://docs.gitlab.com/user/project/integrations/webhooks/ ("Signing tokens" and "Delivery headers")
//   Alertmanager: https://prometheus.io/docs/alerting/latest/configuration/

export const WEBHOOK_PRESETS = {
  github: {
    label: "GitHub",
    description: "Issues, pull requests, failed workflow runs",
    auth: {
      type: "hmac-sha256",
      header: "X-Hub-Signature-256",
      prefix: "sha256=",
      encoding: "hex",
    },
    duplicates: {
      header: "X-GitHub-Delivery",
      window: "24h",
    },
    filters: [
      { header: "X-GitHub-Event", in: ["issues"] },
      { path: "action", in: ["labeled"] },
      { path: "label.name", in: ["agent"] },
      { path: "issue.user.login", in: [""] },
    ],
    variables: {
      issue: { path: "issue.number", type: "number" },
    },
    prompt: "Investigate issue #{{issue}} of this repository and open a pull request with a fix. Comment on the issue with a link to it.",
    authorFilterIndex: 3,
    samples: {
      "Issue labeled": {
        action: "labeled",
        issue: {
          number: 42,
          title: "Fix login timeout",
          user: { login: "alice" },
          labels: [{ name: "agent" }],
        },
        repository: { full_name: "alice/app" },
        sender: { login: "alice" },
        label: { name: "agent" },
      },
      "Pull request opened": {
        action: "opened",
        pull_request: {
          number: 15,
          title: "Add retry logic",
          user: { login: "alice" },
        },
        repository: { full_name: "alice/app" },
        sender: { login: "alice" },
      },
      "Failed workflow run": {
        action: "completed",
        workflow_run: {
          name: "CI",
          conclusion: "failure",
          head_branch: "main",
          pull_requests: [{ number: 15 }],
        },
        repository: { full_name: "alice/app" },
        sender: { login: "github-actions[bot]" },
      },
    },
  },

  gitlab: {
    label: "GitLab",
    description: "Failed pipelines, issues, merge requests",
    // GitLab's "Signing tokens" section documents webhook-id, webhook-timestamp,
    // and webhook-signature: v1,…; its signing token is whsec_ plus base64. The
    // "Delivery headers" section says webhook-id is unique across retries (and
    // equal to Idempotency-Key). Standard Webhooks reads fixed headers, so
    // auth.header is intentionally absent.
    auth: {
      type: "standard-webhooks",
    },
    duplicates: {
      header: "webhook-id",
      window: "24h",
    },
    filters: [
      { header: "X-Gitlab-Event", in: ["Issue Hook"] },
      { path: "object_attributes.state", in: ["opened"] },
      { path: "user.username", in: [""] },
    ],
    variables: {
      issue: { path: "object_attributes.iid", type: "number" },
    },
    prompt: "Investigate issue #{{issue}} and propose a fix.",
    authorFilterIndex: 2,
    samples: {
      "Issue opened": {
        object_kind: "issue",
        event_type: "issue",
        object_attributes: {
          iid: 42,
          title: "Memory leak in parser",
          state: "opened",
        },
        user: { username: "alice" },
        project: { path_with_namespace: "alice/app" },
      },
      "Failed pipeline": {
        object_kind: "pipeline",
        event_type: "pipeline",
        object_attributes: {
          id: 1001,
          status: "failed",
          ref: "main",
        },
        user: { username: "alice" },
        project: { path_with_namespace: "alice/app" },
      },
      "Merge request opened": {
        object_kind: "merge_request",
        event_type: "merge_request",
        object_attributes: {
          iid: 7,
          title: "Fix null pointer",
          state: "opened",
        },
        user: { username: "alice" },
        project: { path_with_namespace: "alice/app" },
      },
    },
  },

  alertmanager: {
    label: "Alertmanager",
    description: "Firing alerts from Prometheus Alertmanager",
    auth: {
      type: "token",
      header: "Authorization",
      prefix: "Bearer ",
    },
    duplicates: {
      path: "groupKey",
      window: "4h",
    },
    filters: [
      { path: "status", in: ["firing"] },
    ],
    variables: {
      alertname: { path: "commonLabels.alertname", type: "pattern", pattern: "[a-zA-Z0-9_-]+" },
    },
    prompt: "Investigate the {{alertname}} alert and take corrective action.",
    authorFilterIndex: null,
    samples: {
      "Firing alert": {
        status: "firing",
        groupKey: "alertname:HighCPU",
        commonLabels: {
          alertname: "HighCPU",
          severity: "critical",
        },
        alerts: [
          {
            labels: {
              alertname: "HighCPU",
              instance: "node-1",
            },
            annotations: {
              summary: "CPU usage above 90%",
            },
          },
        ],
      },
    },
  },

  custom: {
    label: "Anything else",
    description: "Any system that can send signed JSON",
    auth: {
      type: "hmac-sha256",
      header: "X-Webhook-Signature",
      prefix: "",
      encoding: "hex",
    },
    duplicates: null,
    filters: [],
    variables: {
      version: { path: "version", type: "pattern", pattern: "[0-9.]+" },
    },
    prompt: "Review deployment version {{version}}.",
    authorFilterIndex: null,
    samples: {
      "Example request": {
        event: "deploy",
        environment: "production",
        version: "1.2.3",
      },
    },
  },
};
