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
