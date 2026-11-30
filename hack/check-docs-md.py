#!/usr/bin/env python3
"""Validate generated Markdown copies and llms.txt after mkdocs + gen-docs-md.

This script runs after `mkdocs build --strict` and `hack/gen-docs-md.py`
have completed.  It performs independent checks that do not rely on the
gen script's own assertions:

1. Every nav page has a corresponding .md copy under md/
2. No excluded source file (exclude_docs) appears under md/
3. Relative Markdown links between copies resolve to existing files
4. llms.txt exists, is readable, and references every nav page
5. #433 guide pages (getting-started, conventions) appear automatically
6. Root index.md and nested paths are present

Exits 0 on success, non-zero with a descriptive message on failure.
Designed to be called from hack/check-docs.sh or CI.
"""

import os
import re
import sys

import yaml


def main():
    site_dir = "docs-site"
    md_dir = os.path.join(site_dir, "md")
    llms_path = os.path.join(site_dir, "llms.txt")
    config_path = "mkdocs.yml"

    if not os.path.isdir(md_dir):
        raise SystemExit(f"md/ directory not found in {site_dir} — gen-docs-md.py may not have run")

    if not os.path.isfile(llms_path):
        raise SystemExit(f"llms.txt not found in {site_dir}")

    # Load mkdocs.yml to get authoritative nav and exclude_docs.
    with open(config_path) as f:
        cfg = yaml.safe_load(f)

    docs_dir = cfg.get("docs_dir", "docs")
    exclude_patterns = parse_exclude_docs(cfg.get("exclude_docs", ""))
    nav = cfg.get("nav")
    if not nav:
        raise SystemExit("No nav in mkdocs.yml")

    # Collect expected nav page paths from the nav config.
    expected_pages = set()
    collect_nav_paths(nav, expected_pages)

    if not expected_pages:
        raise SystemExit("No nav pages resolved from mkdocs.yml")

    # ---- Check 1: every nav page has a .md copy ----
    missing = []
    for src_uri in expected_pages:
        md_path = os.path.join(md_dir, src_uri)
        if not os.path.isfile(md_path):
            missing.append(src_uri)

    if missing:
        raise SystemExit(
            f"Missing Markdown copies for nav pages: {', '.join(sorted(missing))}"
        )

    # ---- Check 2: no excluded source appears under md/ ----
    md_files = set()
    for root, _, files in os.walk(md_dir):
        for fname in files:
            rel = os.path.relpath(os.path.join(root, fname), md_dir)
            md_files.add(rel)

    excluded_found = []
    for md_file in md_files:
        if md_file == "llms.txt":
            continue
        for pattern in exclude_patterns:
            if match_pattern(pattern, md_file):
                excluded_found.append(md_file)
                break

    if excluded_found:
        raise SystemExit(
            f"Excluded files found under md/: {', '.join(sorted(excluded_found))}"
        )

    # ---- Check 3: relative links resolve ----
    link_errors = []
    for md_file in sorted(md_files):
        if md_file == "llms.txt":
            continue
        full = os.path.join(md_dir, md_file)
        with open(full, encoding="utf-8") as f:
            content = f.read()

        # Find Markdown links: [text](path)
        for m in re.finditer(r"\]\(([^)#\s][^)\s]*)\)", content):
            link_path = m.group(1)
            # Skip external URLs, anchors-only, and image links
            if link_path.startswith(("http://", "https://", "#", "!")):
                continue
            # Resolve relative to the current file's directory
            base_dir = os.path.dirname(md_file)
            resolved = os.path.normpath(os.path.join(base_dir, link_path))
            # Markdown links may omit .md extension
            target = os.path.join(md_dir, resolved)
            target_md = target + ".md" if not resolved.endswith(".md") else target
            if not os.path.isfile(target) and not os.path.isfile(target_md):
                # The link may point to a non-.md file (image, etc.) — skip
                if not resolved.endswith((".md", ".png", ".jpg", ".gif", ".svg")):
                    continue
                link_errors.append(f"{md_file}: unresolved link {link_path} → {resolved}")

    if link_errors:
        for err in link_errors[:10]:
            print(f"  {err}", file=sys.stderr)
        raise SystemExit(
            f"{len(link_errors)} unresolved relative link(s) in Markdown copies"
        )

    # ---- Check 4: llms.txt references every nav page ----
    with open(llms_path, encoding="utf-8") as f:
        llms_content = f.read()

    if len(llms_content.strip().split("\n")) < 3:
        raise SystemExit("llms.txt is too short — may not have generated properly")

    llms_page_refs = set()
    for m in re.finditer(r"\]\(([^)]+)\)", llms_content):
        llms_page_refs.add(m.group(1))

    for src_uri in expected_pages:
        md_rel = os.path.join("md", src_uri)
        if md_rel not in llms_page_refs:
            raise SystemExit(
                f"llms.txt missing reference to nav page {src_uri} (expected link {md_rel})"
            )

    # ---- Check 5: #433 guide pages present (getting-started, conventions) ----
    guides_present = [p for p in expected_pages if p.startswith("guides/")]
    if not guides_present:
        raise SystemExit("No guides/ pages in nav — #433 guide pages not present")

    for guide in guides_present:
        if not os.path.isfile(os.path.join(md_dir, guide)):
            raise SystemExit(f"Guide page missing: {guide}")

    # ---- Check 6: root index.md present ----
    if "index.md" not in md_files:
        raise SystemExit("Root index.md not found under md/")

    # ---- Check 7: no non-Markdown/non-txt files leaked (except llms.txt) ----
    for md_file in md_files:
        if md_file == "llms.txt":
            continue
        if not (md_file.endswith(".md") or md_file.endswith(".txt")):
            raise SystemExit(
                f"Non-Markdown/text file under md/: {md_file}"
            )

    print(
        f"docs md validation passed: "
        f"{len(md_files)} files, "
        f"{len(expected_pages)} nav pages, "
        f"{len(guides_present)} guide(s), "
        f"llms.txt valid"
    )


def collect_nav_paths(nav, out):
    """Recursively collect file paths from nav config."""
    if isinstance(nav, dict):
        for _, children in nav.items():
            collect_nav_paths(children, out)
    elif isinstance(nav, list):
        for item in nav:
            collect_nav_paths(item, out)
    elif isinstance(nav, str):
        out.add(nav)


def parse_exclude_docs(text):
    """Parse exclude_docs YAML block scalar into patterns."""
    patterns = []
    for line in text.strip().split("\n"):
        line = line.strip()
        if line and not line.startswith("#"):
            patterns.append(line)
    return patterns


def match_pattern(pattern, path):
    """Simple glob-like pattern matching for exclude_docs patterns."""
    if pattern.endswith("/**"):
        prefix = pattern[:-3]
        return path.startswith(prefix + "/") or path == prefix
    if pattern.endswith("*"):
        return path.startswith(pattern[:-1])
    return path == pattern


if __name__ == "__main__":
    main()
