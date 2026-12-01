#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
cp "$root/mkdocs.yml" "$tmp/mkdocs.yml"
cp -R "$root/docs" "$tmp/docs"

# Build docs — the on_post_build hook generates Markdown copies and llms.txt.
mkdocs build --strict --config-file "$tmp/mkdocs.yml"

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
mkdocs build --strict --config-file "$tmp2/mkdocs.yml"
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
AGENTHIVE_DOCS_TRY_IT=0 mkdocs build --strict --config-file "$tmp3/mkdocs.yml"
PAGES_SITE=$(python3 -c "
import yaml
with open('$tmp3/mkdocs.yml') as f:
    cfg = yaml.safe_load(f)
sd = cfg.get('site_dir', 'docs-site')
if not sd.startswith('/'):
    sd = '$tmp3/' + sd
print(sd)
")
# Check the viewer HTML has TRY_IT_ENABLED = false
if grep -q 'TRY_IT_ENABLED = true' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer still has try-it enabled" >&2
  exit 1
fi
if ! grep -q 'TRY_IT_ENABLED = false' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer missing TRY_IT_ENABLED = false" >&2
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

# Pages build: verify embedded spec content is present (not fetching from API).
if ! grep -q '"openapi"' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer missing embedded OpenAPI spec content" >&2
  exit 1
fi
echo "Pages build: viewer has embedded spec content as expected"

# Pages build: verify external-service integrations are disabled.
if ! grep -q 'analytics' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer missing analytics disable config" >&2
  exit 1
fi
if ! grep -q 'hideActions: true' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer missing hideActions to remove external controls" >&2
  exit 1
fi
if ! grep -q 'iframe-worker-shim' "$PAGES_SITE/api/reference/index.html" 2>/dev/null; then
  echo "Pages build: viewer missing iframe worker shim polyfill" >&2
  exit 1
fi
echo "Pages build: external-service integrations disabled as expected"

# Built-in mode: the default build above must have try-it enabled
if grep -q 'TRY_IT_ENABLED = false' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer has try-it disabled — should be enabled" >&2
  exit 1
fi
if ! grep -q 'TRY_IT_ENABLED = true' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer missing TRY_IT_ENABLED = true" >&2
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
if ! grep -q 'analytics' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer missing analytics disable config" >&2
  exit 1
fi
if ! grep -q 'hideActions: true' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer missing hideActions to remove external controls" >&2
  exit 1
fi
if ! grep -q 'iframe-worker-shim' "$SITE_DIR/api/reference/index.html" 2>/dev/null; then
  echo "Built-in build: viewer missing iframe worker shim polyfill" >&2
  exit 1
fi
echo "Built-in build: external-service integrations disabled as expected"
