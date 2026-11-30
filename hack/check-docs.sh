#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
cp "$root/mkdocs.yml" "$tmp/mkdocs.yml"
cp -R "$root/docs" "$tmp/docs"

mkdocs build --strict --config-file "$tmp/mkdocs.yml"

printf '\n[broken-page](missing-target.md)\n' >> "$tmp/docs/index.md"
if mkdocs build --strict --config-file "$tmp/mkdocs.yml" >"$tmp/broken-page.log" 2>&1; then
  echo "strict docs build accepted a broken page link" >&2
  exit 1
fi
cp "$root/docs/index.md" "$tmp/docs/index.md"

printf '\n[broken-anchor](#missing-anchor)\n' >> "$tmp/docs/index.md"
if mkdocs build --strict --config-file "$tmp/mkdocs.yml" >"$tmp/broken-anchor.log" 2>&1; then
  echo "strict docs build accepted a broken anchor link" >&2
  exit 1
fi

echo "strict docs build rejects broken page and anchor links"
