#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
python3 "$root/hack/generate-chart-values.py" --check
cp "$root/mkdocs.yml" "$tmp/mkdocs.yml"
cp -R "$root/docs" "$tmp/docs"

# Build docs — the on_post_build hook generates Markdown copies and llms.txt.
AGENTHIVE_DOCS_SITE_URL=https://docs.invalid/docs/ AGENTHIVE_OPENAPI_SPEC="$root/api/openapi/openapi.yaml" mkdocs build --strict --config-file "$tmp/mkdocs.yml"

# Resolve the site_dir from mkdocs.yml (may be relative or absolute).
SITE_DIR=$(python3 -c "
import yaml
with open('$tmp/mkdocs.yml') as f:
    cfg = yaml.safe_load(f)
sd = cfg.get('site_dir', 'docs-site')
if not sd.startswith('/'):
    sd = '$tmp/' + sd
print(sd)
")

# Validate the generated Markdown copies and llms.txt.
python3 "$root/hack/check-docs-md.py" --site-dir "$SITE_DIR" --config "$tmp/mkdocs.yml"

# Validate UI docs links against the built site.
python3 "$root/hack/check-docs-md.py" --site-dir "$SITE_DIR" --config "$tmp/mkdocs.yml" --check-ui-links --repo-root "$root"

# Negative UI link check: inject a broken fragment into a source file and
# assert that the check fails.
_neg_tmp=$(mktemp -d)
trap 'rm -rf "$tmp" "$tmp2" "$tmp3" "$tmp4" "$_neg_tmp"' EXIT HUP INT TERM
cp -R "$root/web" "$_neg_tmp/web"
# Inject a broken docs link into a copy of docsLinks.js
printf 'const BROKEN = "/docs/use/create-agent/#no-such-anchor";\n' >> "$_neg_tmp/web/src/lib/docsLinks.js"
if python3 "$root/hack/check-docs-md.py" --site-dir "$SITE_DIR" --config "$tmp/mkdocs.yml" --check-ui-links --repo-root "$_neg_tmp"; then
  echo "UI link check should have failed on broken fragment" >&2
  exit 1
fi
echo "UI link check correctly rejects broken fragment"

# The capability setup URLs are also returned by the server from Go source.
# Keep a negative check for the Telegram fragment there, since a missing
# anchor would otherwise render as a plausible but unhelpful setup link.
mkdir -p "$_neg_tmp/internal/instances"
sed 's/#set-up-a-telegram-bot/#no-such-section/' \
  "$root/internal/instances/extension_catalog.go" > "$_neg_tmp/internal/instances/extension_catalog.go"
if python3 "$root/hack/check-docs-md.py" --site-dir "$SITE_DIR" --config "$tmp/mkdocs.yml" --check-ui-links --repo-root "$_neg_tmp"; then
  echo "server capability link check should have failed on broken Telegram fragment" >&2
  exit 1
fi
echo "server capability link check correctly rejects broken Telegram fragment"

# Run negative tests against the same build.
python3 "$root/hack/check-docs-md.py" --site-dir "$SITE_DIR" --config "$tmp/mkdocs.yml" --negative

# Meta-test: strict mode rejects broken page links.
printf '\n[broken-page](missing-target.md)\n' >> "$tmp/docs/index.md"
if mkdocs build --strict --config-file "$tmp/mkdocs.yml" >"$tmp/broken-page.log" 2>&1; then
  echo "strict docs build accepted a broken page link" >&2
  exit 1
fi
cp "$root/docs/index.md" "$tmp/docs/index.md"

# Meta-test: strict mode rejects broken anchor links.
printf '\n[broken-anchor](#missing-anchor)\n' >> "$tmp/docs/index.md"
if mkdocs build --strict --config-file "$tmp/mkdocs.yml" >"$tmp/broken-anchor.log" 2>&1; then
  echo "strict docs build accepted a broken anchor link" >&2
  exit 1
fi

echo "strict docs build rejects broken page and anchor links"
cp "$root/docs/index.md" "$tmp/docs/index.md"

# Meta-test: a split-page redirect to a section that doesn't exist fails
# the build, so old #fragment links can't silently land on the wrong place.
# Builds in its own directory: a failed build leaves a half-written site.
tmp5=$(mktemp -d)
trap 'rm -rf "$tmp" "$_neg_tmp" "$tmp5"' EXIT HUP INT TERM
cp "$root/mkdocs.yml" "$tmp5/mkdocs.yml"
cp -R "$root/docs" "$tmp5/docs"
sed 's|"use/tasks/#show-finished-tasks"|"use/tasks/#no-such-section"|' \
  "$root/docs/mkdocs_hooks.py" > "$tmp5/docs/mkdocs_hooks.py"
if AGENTHIVE_OPENAPI_SPEC="$root/api/openapi/openapi.yaml" mkdocs build --strict --config-file "$tmp5/mkdocs.yml" >"$tmp5/broken-redirect.log" 2>&1; then
  echo "docs build accepted a redirect to a missing section" >&2
  exit 1
fi
if ! grep -q "has no #no-such-section" "$tmp5/broken-redirect.log"; then
  echo "docs build failed, but not on the missing redirect section:" >&2
  tail -20 "$tmp5/broken-redirect.log" >&2
  exit 1
fi
rm -rf "$tmp5"
echo "redirects to missing sections are rejected"

# Meta-test: excluded nav leak — rebuild with an excluded file in nav and
# confirm the Markdown copy is not generated.
tmp2=$(mktemp -d)
trap 'rm -rf "$tmp" "$tmp2"' EXIT HUP INT TERM
cp "$root/mkdocs.yml" "$tmp2/mkdocs.yml"
cp -R "$root/docs" "$tmp2/docs"
python3 -c "
import yaml
with open('$tmp2/mkdocs.yml') as f:
    cfg = yaml.safe_load(f)
cfg['nav'].append({'Excluded': 'architecture.md'})
with open('$tmp2/mkdocs.yml', 'w') as f:
    yaml.safe_dump(cfg, f, default_flow_style=False)
"
AGENTHIVE_OPENAPI_SPEC="$root/api/openapi/openapi.yaml" mkdocs build --strict --config-file "$tmp2/mkdocs.yml"
if [ -f "$tmp2/docs-site/architecture.md" ]; then
  echo "excluded nav leak: architecture.md was copied despite exclude_docs" >&2
  exit 1
fi
echo "excluded nav leak test passed"

# Pages mode: rebuild with AGENTHIVE_DOCS_TRY_IT=0 and verify the viewer
# has try-it disabled, uses relative base paths, and embeds the spec.
tmp3=$(mktemp -d)
trap 'rm -rf "$tmp" "$tmp2" "$tmp3"' EXIT HUP INT TERM
cp "$root/mkdocs.yml" "$tmp3/mkdocs.yml"
cp -R "$root/docs" "$tmp3/docs"
(cd "$tmp3" && AGENTHIVE_DOCS_TRY_IT=0 AGENTHIVE_DOCS_SITE_URL=https://vadimzharov.github.io/agenthive/ AGENTHIVE_OPENAPI_SPEC="$root/api/openapi/openapi.yaml" mkdocs build --strict --config-file mkdocs.yml)
PAGES_SITE=$(python3 -c "
import yaml
with open('$tmp3/mkdocs.yml') as f:
    cfg = yaml.safe_load(f)
sd = cfg.get('site_dir', 'docs-site')
if not sd.startswith('/'):
    sd = '$tmp3/' + sd
print(sd)
")
# Check the viewer HTML has try-it disabled (hideTestRequestButton: true in JSON config)
if grep -q '"hideTestRequestButton":false' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer still has try-it enabled" >&2
  exit 1
fi
if ! grep -q '"hideTestRequestButton":true' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer missing hideTestRequestButton: true" >&2
  exit 1
fi
echo "Pages build: viewer has try-it disabled as expected"

# Pages build: verify relative base paths (not absolute /docs/ paths).
if grep -q 'href="/docs/js/scalar.style.css"' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer uses absolute paths — must use relative paths for project prefix" >&2
  exit 1
fi
if ! grep -q 'href=".*scalar.style.css"' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer missing stylesheet reference" >&2
  exit 1
fi
echo "Pages build: viewer uses relative base paths as expected"

# Pages build: spec is a separate JSON asset, not inline script data.
if grep -q '"openapi"' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: OpenAPI data must not be injected into inline script" >&2
  exit 1
fi

# Pages build: verify external-service integrations are disabled.
if ! grep -q '"telemetry":false' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer missing telemetry disable config" >&2
  exit 1
fi
if ! grep -q '"showDeveloperTools":"never"' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer must set showDeveloperTools: 'never'" >&2
  exit 1
fi
if ! grep -q 'removeExternalActions' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer missing removal of unsupported external controls" >&2
  exit 1
fi
if ! grep -q 'iframe-worker-shim' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer missing iframe worker shim polyfill" >&2
  exit 1
fi
echo "Pages build: external-service integrations disabled as expected"
# Static mode must fail closed with a useful message when the spec input is absent.
tmp4=$(mktemp -d)
trap 'rm -rf "$tmp" "$tmp2" "$tmp3" "$tmp4"' EXIT HUP INT TERM
cp "$root/mkdocs.yml" "$tmp4/mkdocs.yml"
cp -R "$root/docs" "$tmp4/docs"
if (cd "$tmp4" && env -u AGENTHIVE_OPENAPI_SPEC AGENTHIVE_DOCS_TRY_IT=0 mkdocs build --strict --config-file mkdocs.yml) >"$tmp4/missing-spec.log" 2>&1; then
  echo "Pages build succeeded without AGENTHIVE_OPENAPI_SPEC" >&2
  exit 1
fi
if ! grep -q 'requires AGENTHIVE_OPENAPI_SPEC' "$tmp4/missing-spec.log"; then
  cat "$tmp4/missing-spec.log" >&2
  echo "Pages build failed without a clear missing-spec error" >&2
  exit 1
fi
echo "Pages build: missing explicit spec input fails clearly"
if [ ! -s "$PAGES_SITE/api/openapi.json" ]; then
  echo "Pages build: standalone OpenAPI JSON asset missing" >&2
  exit 1
fi
if ! grep -q '"listInstances"' "$PAGES_SITE/api/openapi.json"; then
  echo "Pages build: standalone OpenAPI JSON asset has no operations" >&2
  exit 1
fi

# Built-in mode: the default build above must have try-it enabled
if grep -q '"hideTestRequestButton":true' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer has try-it disabled — should be enabled" >&2
  exit 1
fi
if ! grep -q '"hideTestRequestButton":false' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer missing hideTestRequestButton: false" >&2
  exit 1
fi
echo "Built-in build: viewer has try-it enabled as expected"

# Built-in build: verify absolute paths for live instance.
if ! grep -q 'href="/docs/js/scalar.style.css"' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer missing absolute stylesheet path" >&2
  exit 1
fi
echo "Built-in build: viewer uses absolute paths as expected"

# Built-in build: verify NO embedded spec (fetches from live API).
if grep -q '"openapi":' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer has embedded spec — should fetch from API" >&2
  exit 1
fi
echo "Built-in build: viewer fetches spec from API as expected"

# Built-in build: verify external-service integrations are disabled.
if ! grep -q '"telemetry":false' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer missing telemetry disable config" >&2
  exit 1
fi
if ! grep -q '"showDeveloperTools":"never"' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer must set showDeveloperTools: 'never'" >&2
  exit 1
fi
if ! grep -q 'removeExternalActions' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer missing removal of unsupported external controls" >&2
  exit 1
fi
if ! grep -q 'iframe-worker-shim' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer missing iframe worker shim polyfill" >&2
  exit 1
fi
echo "Built-in build: external-service integrations disabled as expected"

# Check every generated page under both supported mount paths, including 404.
python3 "$root/hack/check-docs-pages.py" "$SITE_DIR" --prefix /docs/
python3 "$root/hack/check-docs-pages.py" "$PAGES_SITE" --prefix /agenthive/
python3 "$root/hack/check-docs-pages.py" --negative

# Opt-in because the regular docs build container intentionally has no Node
# or browser runtime. The browser suite exercises both builds when requested.
if [ "${AGENTHIVE_RUN_BROWSER_TESTS:-0}" = "1" ]; then
  if [ ! -f "$root/web/node_modules/playwright/index.mjs" ]; then
    echo "Chromium checks require web dependencies; install them with npm ci in web/" >&2
    exit 1
  fi
  node "$root/hack/check-docs-browser.mjs" "$SITE_DIR" --spec "$PAGES_SITE/api/openapi.json"
  node "$root/hack/check-docs-browser.mjs" "$PAGES_SITE" --pages --spec "$PAGES_SITE/api/openapi.json"
fi
