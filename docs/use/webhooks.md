# Webhooks

A **webhook** lets another system — GitHub, GitLab, Alertmanager, a CI
pipeline, or a script — start work on your agents by sending a signed HTTP
request. You write the prompt in advance. A request can only fill in small,
checked values such as an issue number; it can never pass free text, choose
the agent, or pick repositories.

Webhooks are unavailable when sign-in is turned off (see [Sign-in](../admin/sign-in.md)), because there is no owner to act for.

## Creating a webhook

1. Go to the **Webhooks** page and click **New webhook**.
2. Choose a preset: **GitHub**, **GitLab**, **Alertmanager**, or **Anything else**. The preset only fills in the form with sensible defaults.
3. Fill in the one-page editor:

   - **Sender**: authentication type, header, and prefix. The preset pre-fills these from the platform's documentation.
   - **Secret**: generate one, or paste one the platform provides (GitLab generates its own signing token).
   - **Filters**: conditions every request must match. A filter reads a header or a path in the JSON body and checks it against a list of values. All filters must match.
   - **Variables**: small, typed values extracted from the request and inserted into the prompt. Types are **number** (a whole number), **choice** (one of a fixed list), or **pattern** (a regular expression with a restricted character set).
   - **Prompt**: fixed text with `{{variable}}` placeholders. AgentHive appends a safety note reminding the agent that content it reads may be from strangers.
   - **Runs**: target either an existing persistent agent (**task on this agent**) or a template (**new agent from template**).
   - **Limits**: maximum starts per hour (default 20, range 1–120).
4. Use the **Try it** panel next to the form: paste a sample request or pick one of the preset samples. The panel shows which filters match, what values the variables resolve to, and the final prompt the agent would receive.
5. Click **Create**. You'll see the webhook URL and the secret (shown once).

## Connecting any system

Every webhook has a URL like `https://your-agenthive/hooks/<webhook-id>`.
Send a POST request with `Content-Type: application/json` and the JSON body.
Sign it using the authentication scheme you configured:

**HMAC-SHA256 (GitHub's scheme):**

```sh
URL='https://your-agenthive/hooks/<webhook-id>'
SECRET='<webhook-secret>'
printf '%s' '{"issue":{"number":42}}' > body.json
SIG=$(openssl dgst -sha256 -hmac "$SECRET" body.json | awk '{print $2}')
curl -X POST "$URL" -H 'Content-Type: application/json' \
  -H "X-Hub-Signature-256: sha256=$SIG" --data-binary @body.json
```

**Standard Webhooks (GitLab's scheme):** the secret is `whsec_` followed by
base64. The signature covers `webhook-id.timestamp.rawBody`.

**Token (Alertmanager's scheme):** send the secret in a header, for example
`Authorization: Bearer <secret>`.

See the [API guide](../api/guides/webhooks.md) for complete curl examples for
each scheme.

## Recipe: GitHub

1. On the **Webhooks** page, click **New webhook** and choose **GitHub**.
2. The form is pre-filled with GitHub's authentication (`X-Hub-Signature-256`,
   `sha256=` prefix, hex encoding) and filters for issues labeled `agent`.
3. Add a filter on `issue.user.login` with your GitHub username so only your
   issues start an agent.
4. Set the **Runs** target to an agent or template, add your repository if
   needed, and write the prompt (for example: `Investigate issue #{{issue}}
   and open a PR with a fix.`).
5. Click **Create**, then copy the webhook URL and secret.
6. In your GitHub repository, go to **Settings > Webhooks > Add webhook**:
   - **Payload URL**: paste the AgentHive webhook URL
   - **Content type**: `application/json` (**important** — GitHub defaults to
     `form-encoded` which won't work)
   - **Secret**: paste the AgentHive secret
   - **Events**: select **Issues** (or **Let me select individual events** and
     choose the events you want)
7. Save. The webhook is live.

## Recipe: GitLab

GitLab generates its own signing token, so you create the webhook first, then
paste the token GitLab gives you.

1. On the **Webhooks** page, click **New webhook** and choose **GitLab**.
2. Choose **Paste** for the secret (leave it empty for now), configure your
   filters and prompt, then click **Create**. The webhook will show **Needs
   secret** until you add one.
3. In your GitLab project, go to **Settings > Webhooks**:
   - **URL**: paste the AgentHive webhook URL
   - **Signing token**: select **Generate signing token** and copy it. GitLab sends the signing token in the Standard Webhooks signature headers.
   - **Trigger**: select the events you want (Issues, Pipelines, etc.)
   - Uncheck **Enable SSL verification** only if your AgentHive uses a
     self-signed certificate
4. Save the webhook in GitLab, then go back to AgentHive, click **Rotate
   secret** on your webhook, choose **Paste**, and paste the GitLab signing
   token. The webhook is now live.

## Recipe: Alertmanager

1. On the **Webhooks** page, click **New webhook** and choose **Alertmanager**.
2. The form is pre-filled with Bearer token auth and a filter on
   `status: firing`.
3. Configure the prompt (for example: `Investigate the {{alertname}} alert
   and take corrective action.`).
4. In your Alertmanager configuration, add a receiver:

   ```yaml
   receivers:
     - name: 'agenthive'
       webhook_configs:
         - url: 'https://your-agenthive/hooks/<webhook-id>'
           http_config:
             bearer_token: '<webhook-secret>'
   ```

5. Route alerts to it:

   ```yaml
   route:
     receiver: 'agenthive'
     group_by: ['alertname']
     group_wait: 30s
     group_interval: 5m
   ```

## Paste a request (Anything else)

For systems without a preset, choose **Anything else** and configure the form
manually:

1. Set the **auth** type, header, and prefix to match your system's signing
   scheme.
2. Add **filters** that match the events you care about.
3. Add **variables** to extract values from the request.
4. Use **Try it** with a pasted request to verify filters match and variables
   resolve correctly before saving.

## Delivery history and troubleshooting

Click a webhook row to expand its **delivery history**. It shows:

- **Deliveries**: recent starts, rejections, and failures — with the time,
  result, variable values, reason, and links to the agent and task.
- **Ignored**: requests that didn't match a filter — showing which filter
  failed and the value it saw. This helps you tune filters.

**Common problems:**

- **NEEDS SECRET**: the webhook was created without a secret (the GitLab
  flow). Add one with **Rotate secret > Paste**.
- **rejected — invalid credentials**: the signature or token is wrong.
  Check the header name, prefix, and encoding match the platform.
- **rejected — rate limit exceeded**: the webhook hit `maxPerHour`. Increase
  it or check why requests are repeating.
- **ignored**: a filter didn't match. Check the **Ignored** tab to see which
  filter failed and what value the request had.

## Security: author filters

A webhook without an author filter accepts requests from any sender that
matches the other filters. On a public repository, anyone can open an issue
or comment, which would start your agent. **Always add a filter on the
author's identity** (such as `issue.user.login` for GitHub, or
`user.username` for GitLab) with only your usernames.

The form shows a warning if you remove the author filter, but still allows
saving.

Even with an author filter, an agent that reads issues or comments may see
content from strangers. Give the agent few credentials — a token for one
repository, no cluster access — to limit what a misled agent can do.
