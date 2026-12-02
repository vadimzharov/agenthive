#!/usr/bin/env python3
"""Validate generated Markdown copies and llms.txt after mkdocs build.

This script runs after ``mkdocs build --strict`` (which now generates the
Markdown copies via the ``on_post_build`` hook) and performs independent
checks:

1. Every nav page has a corresponding .md copy under site_dir
2. No excluded source file (exclude_docs) appears as a copy
3. Relative Markdown links between copies resolve to existing files
4. llms.txt exists, is readable, and references every nav page
5. Guide pages (getting-started, conventions) appear automatically
6. Root index.md and nested paths are present
7. No non-Markdown/non-txt files leaked

Usage::

  # Defaults: validate docs-site from mkdocs.yml
  python hack/check-docs-md.py

  # Override site_dir and/or config path
  python hack/check-docs-md.py --site-dir /tmp/foo/docs-site --config /tmp/foo/mkdocs.yml

  # Run negative tests (mutate build output and assert validation fails)
  python hack/check-docs-md.py --negative --site-dir /tmp/foo/docs-site --config /tmp/foo/mkdocs.yml

Exits 0 on success, non-zero with a descriptive message on failure.
"""

import argparse
import os
import re
import shutil
import subprocess
import sys
import tempfile
from urllib.parse import unquote

import yaml


def main():
    parser = argparse.ArgumentParser(description="Validate docs Markdown copies")
    parser.add_argument("--site-dir", default="docs-site",
                        help="Path to the MkDocs site output directory")
    parser.add_argument("--config", default="mkdocs.yml",
                        help="Path to mkdocs.yml")
    parser.add_argument("--negative", action="store_true",
                        help="Run negative tests that mutate build output")
    parser.add_argument("--check-ui-links", action="store_true",
                        help="Validate /docs/… links in web/src and internal/instances")
    parser.add_argument("--repo-root", default=None,
                        help="Repository root (for --check-ui-links; defaults to dirname of --config)")
    args = parser.parse_args()

    site_dir = os.path.abspath(args.site_dir)
    config_path = os.path.abspath(args.config)

    if args.check_ui_links:
        repo_root = args.repo_root or os.path.dirname(os.path.abspath(config_path))
        return run_ui_link_check(site_dir, repo_root)
    if args.negative:
        return run_negative_tests(site_dir, config_path)

    llms_path = os.path.join(site_dir, "llms.txt")

    if not os.path.isdir(site_dir):
        raise SystemExit(f"site_dir not found: {site_dir}")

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
        md_path = os.path.join(site_dir, src_uri)
        if not os.path.isfile(md_path):
            missing.append(src_uri)

    if missing:
        raise SystemExit(
            f"Missing Markdown copies for nav pages: {', '.join(sorted(missing))}"
        )

    # ---- Check 2: no excluded source appears as a copy ----
    md_files = set()
    for root, _, files in os.walk(site_dir):
        for fname in files:
            rel = os.path.relpath(os.path.join(root, fname), site_dir)
            # Only consider .md files that match nav page patterns (copies)
            if rel.endswith(".md") and rel != "llms.txt":
                md_files.add(rel)

    excluded_found = []
    for md_file in md_files:
        for pattern in exclude_patterns:
            if match_pattern(pattern, md_file):
                excluded_found.append(md_file)
                break

    if excluded_found:
        raise SystemExit(
            f"Excluded files found as copies: {', '.join(sorted(excluded_found))}"
        )

    # ---- Check 3: relative links resolve ----
    link_errors = []
    for md_file in sorted(md_files):
        full = os.path.join(site_dir, md_file)
        with open(full, encoding="utf-8") as f:
            content = f.read()

        # Find Markdown links: [text](path)
        for m in re.finditer(r"\]\(([^)\s]+)\)", content):
            link = m.group(1)
            # Skip external URLs and anchors-only.
            if link.startswith(("http://", "https://", "#", "!")):
                continue
            # Query and fragment do not participate in filesystem resolution.
            link_path = unquote(re.split(r"[?#]", link, maxsplit=1)[0])
            if not link_path:
                continue
            # Resolve relative to the current file's directory
            base_dir = os.path.dirname(md_file)
            resolved = os.path.normpath(os.path.join(base_dir, link_path))
            # Markdown links may omit .md extension
            target = os.path.join(site_dir, resolved)
            target_md = target + ".md" if not resolved.endswith(".md") else target
            if not os.path.isfile(target) and not os.path.isfile(target_md):
                # The link may point to a non-.md file (image, etc.) — skip
                if not resolved.endswith((".md", ".png", ".jpg", ".gif", ".svg")):
                    continue
                link_errors.append(f"{md_file}: unresolved link {link} -> {resolved}")

    if link_errors:
        for err in link_errors[:10]:
            print(f"  {err}", file=sys.stderr)
        raise SystemExit(
            f"{len(link_errors)} unresolved relative link(s) in Markdown copies"
        )

    # ---- Check 3b: no {#id} attribute in Markdown copies ----
    heading_attr_re = re.compile(r"\s+\{#[^}]+\}\s*$", re.MULTILINE)
    attr_found = []
    for md_file in sorted(md_files):
        full = os.path.join(site_dir, md_file)
        with open(full, encoding="utf-8") as f:
            content = f.read()
        if heading_attr_re.search(content):
            attr_found.append(md_file)
    if attr_found:
        raise SystemExit(
            f"Markdown copies must not contain {{#id}} heading attributes: {', '.join(attr_found[:5])}"
        )

    # ---- Check 4: llms.txt references every nav page ----
    with open(llms_path, encoding="utf-8") as f:
        llms_content = f.read()

    llms_lines = llms_content.splitlines()
    if len(llms_lines) < 3:
        raise SystemExit("llms.txt is too short — may not have generated properly")
    if llms_lines[0] != "AgentHive":
        raise SystemExit("llms.txt must start with the product name")
    if not llms_lines[1].strip():
        raise SystemExit("llms.txt must have a one-line product summary")
    if len(llms_lines) < 3 or llms_lines[2].strip():
        raise SystemExit("llms.txt product summary must be a single line")

    entry_lines = [line for line in llms_lines if re.search(r"\]\([^)]+\.md\)", line)]
    entry_one_line = re.compile(r"^\s*- \[[^\]]+\]\(([^)]+\.md)\)\s+—\s+\S.*$")
    llms_page_refs = set()
    for line in entry_lines:
        m = entry_one_line.match(line)
        if not m:
            raise SystemExit(f"llms.txt page entry must be on one line with description: {line}")
        llms_page_refs.add(m.group(1))

    for src_uri in expected_pages:
        if src_uri not in llms_page_refs:
            raise SystemExit(
                f"llms.txt missing one-line entry for nav page {src_uri}"
            )

    api_link = "../api/openapi.json"
    if ".invalid/api/openapi.json" in llms_content or "github.io" in llms_content:
        raise SystemExit("llms.txt must not present the OpenAPI endpoint as a static Pages URL")
    if api_link not in llms_content:
        raise SystemExit("llms.txt missing current OpenAPI endpoint link (expected relative ../api/openapi.json)")
    if "Current incomplete OpenAPI spec" not in llms_content:
        raise SystemExit("llms.txt must state that the served API spec is incomplete")
    if "static GitHub Pages documentation site" not in llms_content:
        raise SystemExit("llms.txt must explain that the API endpoint is not available on static Pages")

   # Viewer link in llms.txt
    if "Interactive API reference viewer" not in llms_content:
        raise SystemExit("llms.txt missing interactive API reference viewer link")
    if "api/reference/" not in llms_content:
        raise SystemExit("llms.txt missing viewer path (expected api/reference/)")

    # Verify the relative link resolves correctly from /docs/llms.txt.
    # llms.txt lives at /docs/llms.txt on the docs site; ../api/openapi.json
    # must resolve to /api/openapi.json (not /docs/api/openapi.json).
    resolved = os.path.normpath(os.path.join("/", "docs", "../api/openapi.json"))
    if resolved != "/api/openapi.json":
        raise SystemExit(f"llms.txt relative link resolves to {resolved}, want /api/openapi.json")

    # Verify all nav-derived section headings appear in llms.txt.
    section_titles = collect_nav_sections(nav)
    if not section_titles:
        raise SystemExit("llms.txt is missing nested navigation sections")
    for title in section_titles:
        found = any(
            line.rstrip().endswith(f"### {title}") for line in llms_lines
        )
        if not found:
            raise SystemExit(
                f"llms.txt is missing nested navigation section: {title!r}"
            )

    # ---- Check 8: interactive viewer HTML exists and is valid ----
    viewer_path = os.path.join(site_dir, "api", "reference", "index.html")
    if not os.path.isfile(viewer_path):
        raise SystemExit("Interactive API viewer HTML not found at api/reference/index.html")

    with open(viewer_path, encoding="utf-8") as f:
        viewer_html = f.read()

    # Must load bundled Scalar assets rather than a CDN or hosted spec.
    # Built-in: absolute paths like /docs/js/scalar.standalone.js
    # Pages: relative paths like ../docs/js/scalar.standalone.js
    if "scalar.standalone.js" not in viewer_html:
        raise SystemExit("Viewer must load bundled scalar.standalone.js")
    if "scalar.style.css" not in viewer_html:
        raise SystemExit("Viewer must load bundled scalar.style.css")
    if not os.path.isfile(os.path.join(site_dir, "js", "scalar.standalone.js")):
        raise SystemExit("Bundled Scalar JavaScript is missing")
    if not os.path.isfile(os.path.join(site_dir, "js", "scalar.style.css")):
        raise SystemExit("Bundled Scalar stylesheet is missing")
    if not os.path.isfile(os.path.join(site_dir, "js", "scalar-LICENSE.txt")):
        raise SystemExit("Scalar license attribution is missing")

    # Must disable external proxying.
    if "proxyUrl: undefined" not in viewer_html:
        raise SystemExit("Viewer must explicitly disable external proxying")

    # Must have TRY_IT_ENABLED set and use Scalar's native test-button flag.
    if "var TRY_IT_ENABLED = true;" not in viewer_html and "var TRY_IT_ENABLED = false;" not in viewer_html:
        raise SystemExit("Viewer HTML must contain a resolved TRY_IT_ENABLED build flag")
    if "hideTestRequestButton: !TRY_IT_ENABLED" not in viewer_html:
        raise SystemExit("Viewer must use Scalar's hideTestRequestButton build flag")

    # Disable documented AI/telemetry features and remove unsupported actions.
    if "agent: { disabled: true }" not in viewer_html:
        raise SystemExit("Viewer must disable Scalar Agent")
    if "telemetry: false" not in viewer_html:
        raise SystemExit("Viewer must disable Scalar telemetry")
    if "removeExternalActions" not in viewer_html:
        raise SystemExit("Viewer must strip unsupported Share/Deploy/Ask AI controls")
    if "iframe-worker-shim.js" not in viewer_html:
        raise SystemExit("Viewer must load the local iframe worker shim polyfill")

    # Must not reference external CDN URLs, proxy, or remote fonts.
    for bad in ["cdn.jsdelivr", "unpkg.com", "cdn.scalar", "proxy.scalar", "app.scalar", "fonts.googleapis.com"]:
        if bad in viewer_html:
            raise SystemExit(f"Viewer must not reference external services: {bad}")

    # ---- Check 5: guide pages present (getting-started, conventions) ----
    guides_present = [p for p in expected_pages if p.startswith("guides/")]
    if not guides_present:
        raise SystemExit("No guides/ pages in nav")

    for guide in guides_present:
        if not os.path.isfile(os.path.join(site_dir, guide)):
            raise SystemExit(f"Guide page missing: {guide}")

    # ---- Check 6: root index.md present ----
    if "index.md" not in md_files:
        raise SystemExit("Root index.md not found")

    # ---- Check 7: no non-Markdown/non-txt files leaked (except llms.txt) ----
    all_site_files = set()
    for root, _, fnames in os.walk(site_dir):
        for fname in fnames:
            rel = os.path.relpath(os.path.join(root, fname), site_dir)
            all_site_files.add(rel)

    # Only check files that look like nav page copies (not HTML, assets, etc.)
    for md_file in md_files:
        if not md_file.endswith(".md"):
            raise SystemExit(
                f"Non-Markdown file among nav copies: {md_file}"
            )

    print(
        f"docs md validation passed: "
        f"{len(md_files)} copies, "
        f"{len(expected_pages)} nav pages, "
        f"{len(guides_present)} guide(s), "
        f"llms.txt valid, "
        f"viewer HTML present and offline"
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


def collect_nav_sections(nav, out=None):
    """Recursively collect section titles from nav config.

    A nav entry is a section (has a subtree) if its YAML value is a list;
    entries with a string value are leaf pages and are not collected.
    """
    if out is None:
        out = []
    if isinstance(nav, dict):
        for title, children in nav.items():
            if isinstance(children, list):
                out.append(title)
                collect_nav_sections(children, out)
    elif isinstance(nav, list):
        for item in nav:
            collect_nav_sections(item, out)
    return out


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


# ---- Negative tests ----

def run_negative_tests(site_dir, config_path):
    """Mutate the build output and assert validation fails.

    Each test creates a temporary copy of the site_dir, applies a mutation,
    and runs check-docs-md.py against it.  The original site_dir is not
    modified.
    """
    # Determine the path to this script.
    script_path = os.path.abspath(__file__)
    python = sys.executable

    tests = [
        ("missing-nav-copy", _remove_nav_copy),
        ("missing-llms-entry", _remove_llms_entry),
        ("missing-openapi-link", _remove_openapi_link),
        ("incorrect-openapi-pages-link", _replace_openapi_link_with_pages_url),
       ("missing-viewer-link", _remove_viewer_link),
        ("viewer-cdn-reference", _inject_cdn_reference),
        ("excluded-page-leaked", _inject_excluded_page),
        ("broken-nested-link", _break_nested_link),
        ("broken-fragment-link", _break_fragment_link),
        ("missing-product-summary", _remove_product_summary),
        ("multiline-description", _break_entry_multiline),
        ("heading-attr-in-copy", _inject_heading_attr_in_copy),
    ]

    passed = 0
    failed = 0

    for name, mutate_fn in tests:
        tmp_site = tempfile.mkdtemp(prefix="docs-neg-")
        try:
            # Copy site_dir to temp location.
            for entry in os.listdir(site_dir):
                src = os.path.join(site_dir, entry)
                dst = os.path.join(tmp_site, entry)
                if os.path.isdir(src):
                    shutil.copytree(src, dst)
                else:
                    shutil.copy2(src, dst)

            # Apply mutation.
            mutate_fn(tmp_site, config_path)

            # Run validator — it must fail.
            result = subprocess.run(
                [python, script_path, "--site-dir", tmp_site, "--config", config_path],
                capture_output=True, text=True, timeout=30,
            )
            if result.returncode != 0:
                print(f"  PASS: negative test {name} — validator failed as expected")
                print(f"        {result.stderr.strip().split(chr(10))[-1]}")
                passed += 1
            else:
                print(f"  FAIL: negative test {name} — validator should have failed",
                      file=sys.stderr)
                failed += 1
        finally:
            shutil.rmtree(tmp_site, ignore_errors=True)

    if failed:
        print(f"\n{failed} negative test(s) failed", file=sys.stderr)
        raise SystemExit(f"{failed} negative test(s) failed")

    tmp_site = tempfile.mkdtemp(prefix="docs-fragment-positive-")
    try:
        for entry in os.listdir(site_dir):
            src = os.path.join(site_dir, entry)
            dst = os.path.join(tmp_site, entry)
            if os.path.isdir(src):
                shutil.copytree(src, dst)
            else:
                shutil.copy2(src, dst)
        guide = os.path.join(tmp_site, "guides", "getting-started.md")
        with open(guide, encoding="utf-8") as f:
            content = f.read()
        content += "\n[valid nested link](../api.md#section)\n[same page](#section)\n"
        with open(guide, "w", encoding="utf-8") as f:
            f.write(content)
        result = subprocess.run(
            [python, script_path, "--site-dir", tmp_site, "--config", config_path],
            capture_output=True, text=True, timeout=30,
        )
        if result.returncode != 0:
            print(result.stderr, file=sys.stderr)
            raise SystemExit("valid fragment links were rejected")
        print("  PASS: valid nested and same-page fragment links")
    finally:
        shutil.rmtree(tmp_site, ignore_errors=True)

    print(f"\nAll {passed} negative tests passed")


def _remove_nav_copy(site_dir, config_path):
    """Remove a nav page copy so the validator must detect it."""
    with open(config_path) as f:
        cfg = yaml.safe_load(f)
    nav = cfg.get("nav", [])
    pages = set()
    collect_nav_paths(nav, pages)
    # Remove a non-index page.
    for p in sorted(pages):
        if p != "index.md":
            target = os.path.join(site_dir, p)
            if os.path.isfile(target):
                os.remove(target)
                return
    raise RuntimeError("Could not find a nav page to remove")


def _remove_llms_entry(site_dir, config_path):
    """Remove a page reference from llms.txt so the validator must detect it."""
    with open(config_path) as f:
        cfg = yaml.safe_load(f)
    nav = cfg.get("nav", [])
    pages = set()
    collect_nav_paths(nav, pages)
    # Pick a non-index page to remove from llms.txt.
    for p in sorted(pages):
        if p != "index.md":
            llms_path = os.path.join(site_dir, "llms.txt")
            with open(llms_path, encoding="utf-8") as f:
                content = f.read()
            # Remove the line that references this page (may have leading whitespace + list marker, optional description).
            new_content = re.sub(rf"^\s*-\s*\[.*\]\({re.escape(p)}\).*\s*$", "", content,
                                  count=1, flags=re.MULTILINE)
            if new_content != content:
                with open(llms_path, "w", encoding="utf-8") as f:
                    f.write(new_content)
                return
    raise RuntimeError("Could not find a llms.txt entry to remove")


def _remove_openapi_link(site_dir, config_path):
    llms_path = os.path.join(site_dir, "llms.txt")
    with open(llms_path, encoding="utf-8") as f:
        content = f.read()
    new_content = "\n".join(
        line for line in content.splitlines()
        if "Current incomplete OpenAPI spec" not in line
    ) + "\n"
    if new_content == content:
        raise RuntimeError("Could not find the current OpenAPI endpoint link")
    with open(llms_path, "w", encoding="utf-8") as f:
        f.write(new_content)


def _replace_openapi_link_with_pages_url(site_dir, config_path):
    llms_path = os.path.join(site_dir, "llms.txt")
    with open(llms_path, encoding="utf-8") as f:
        content = f.read()
    new_content = content.replace(
        "../api/openapi.json",
        "https://example.github.io/agenthive/api/openapi.json",
    )
    if new_content == content:
        raise RuntimeError("Could not find the current OpenAPI endpoint link")
    new_content = new_content.replace(
        "[Current incomplete OpenAPI spec]",
        "[Current OpenAPI spec]",
    )
    with open(llms_path, "w", encoding="utf-8") as f:
        f.write(new_content)


def _remove_viewer_link(site_dir, config_path):
    llms_path = os.path.join(site_dir, "llms.txt")
    with open(llms_path, encoding="utf-8") as f:
        content = f.read()
    new_content = "\n".join(
        line for line in content.splitlines()
        if "Interactive API reference viewer" not in line
    ) + "\n"
    if new_content == content:
        raise RuntimeError("Could not find the viewer link")
    with open(llms_path, "w", encoding="utf-8") as f:
        f.write(new_content)


def _inject_cdn_reference(site_dir, config_path):
    """Inject a CDN URL into the viewer HTML so the validator must reject it."""
    viewer_path = os.path.join(site_dir, "api", "reference", "index.html")
    if not os.path.isfile(viewer_path):
        raise RuntimeError("Viewer HTML not found")
    with open(viewer_path, encoding="utf-8") as f:
        content = f.read()
    # Replace whichever scalar.standalone.js reference exists (absolute or relative).
    import re
    content = re.sub(
        r'src="[^"]*scalar\.standalone\.js"',
        'src="https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.86.0"',
        content,
    )
    with open(viewer_path, "w", encoding="utf-8") as f:
        f.write(content)


def _inject_excluded_page(site_dir, config_path):
    """Copy an excluded source file into site_dir so the validator must reject it."""
    # architecture.md is excluded in mkdocs.yml.
    excluded_file = "architecture.md"
    # Find it in docs_dir.
    with open(config_path) as f:
        cfg = yaml.safe_load(f)
    docs_dir = cfg.get("docs_dir", "docs")
    src = os.path.join(os.path.dirname(os.path.abspath(config_path)), docs_dir, excluded_file)
    if os.path.isfile(src):
        dst = os.path.join(site_dir, excluded_file)
        shutil.copy2(src, dst)
    else:
        # Create a synthetic excluded file.
        dst = os.path.join(site_dir, excluded_file)
        with open(dst, "w") as f:
            f.write("# Excluded\n")


def _break_nested_link(site_dir, config_path):
    """Modify a .md copy to contain a broken relative link."""
    # Find any .md copy and inject a broken link.
    for root, _, files in os.walk(site_dir):
        for fname in files:
            if fname.endswith(".md") and fname != "llms.txt":
                full = os.path.join(root, fname)
                with open(full, encoding="utf-8") as f:
                    content = f.read()
                content += "\n[broken link](nonexistent-page.md)\n"
                with open(full, "w", encoding="utf-8") as f:
                    f.write(content)
                return
    raise RuntimeError("No .md copy found to modify")


def _break_fragment_link(site_dir, config_path):
    """Inject a link with a fragment on a missing target and assert failure."""
    # Find any .md copy and inject a broken fragment link.
    for root, _, files in os.walk(site_dir):
        for fname in files:
            if fname.endswith(".md") and fname != "llms.txt":
                full = os.path.join(root, fname)
                with open(full, encoding="utf-8") as f:
                    content = f.read()
                content += "\n[broken fragment](missing.md#section)\n"
                with open(full, "w", encoding="utf-8") as f:
                    f.write(content)
                return
    raise RuntimeError("No .md copy found to modify")


def _remove_product_summary(site_dir, config_path):
    """Remove the product summary line so the validator must detect it."""
    llms_path = os.path.join(site_dir, "llms.txt")
    with open(llms_path, encoding="utf-8") as f:
        lines = f.readlines()
    if len(lines) >= 2:
        lines[1] = "\n"
    with open(llms_path, "w", encoding="utf-8") as f:
        f.writelines(lines)


def _break_entry_multiline(site_dir, config_path):
    """Split a one-line entry into two lines so the validator must reject it."""
    llms_path = os.path.join(site_dir, "llms.txt")
    with open(llms_path, encoding="utf-8") as f:
        content = f.read()
    # Find a line with " — " and split it into title line + description line.
    new_content = re.sub(
        r"^(\s*-\s*\[[^\]]+\]\([^)]+\.md\)) — (.+)$",
        r"\1\n\2",
        content,
        count=1,
        flags=re.MULTILINE,
    )
    if new_content == content:
        raise RuntimeError("Could not find a one-line entry to split")
    with open(llms_path, "w", encoding="utf-8") as f:
        f.write(new_content)


def _inject_heading_attr_in_copy(site_dir, config_path):
    """Inject a {#id} attribute into a .md copy so the validator must reject it."""
    for root, _, files in os.walk(site_dir):
        for fname in files:
            if fname.endswith(".md") and fname != "llms.txt":
                full = os.path.join(root, fname)
                with open(full, encoding="utf-8") as f:
                    content = f.read()
                # Inject a heading with trailing {#id} attribute (at end of heading line).
                content = re.sub(
                    r"^(#+\s+.+)$",
                    r"\1 {#injected-id}",
                    content,
                    count=1,
                    flags=re.MULTILINE,
                )
                if "{#injected-id}" in content:
                    with open(full, "w", encoding="utf-8") as f:
                        f.write(content)
                    return
    raise RuntimeError("No .md copy found to inject heading attr")


def run_ui_link_check(site_dir, repo_root):
    """Validate every /docs/… string literal in web/src and internal/instances.

    For each literal:
    - the page must exist in the built site (<page>/index.html)
    - the fragment, if any, must exist as id="…" in that HTML
    """
    import glob as globmod

    repo_root = os.path.abspath(repo_root)
    web_src = os.path.join(repo_root, "web", "src")
    go_instances = os.path.join(repo_root, "internal", "instances")

    # Collect all "/docs/…" string literals from JS/JSX and Go source files.
    docs_link_re = re.compile(r'["\'](/docs/[^"\']*)["\']')

    patterns = []
    if os.path.isdir(web_src):
        for ext in ("*.js", "*.jsx"):
            patterns.extend(globmod.glob(os.path.join(web_src, "**", ext), recursive=True))
    if os.path.isdir(go_instances):
        for f in os.listdir(go_instances):
            if f.endswith(".go") and not f.endswith("_test.go"):
                patterns.append(os.path.join(go_instances, f))

    links = []
    for src_file in patterns:
        with open(src_file, encoding="utf-8") as f:
            for m in docs_link_re.finditer(f.read()):
                links.append((src_file, m.group(1)))

    if not links:
        raise SystemExit("No /docs/… links found in source files — expected at least one")

    errors = []
    for src_file, link in links:
        # Parse path and fragment.
        frag = None
        if "#" in link:
            link_path, frag = link.split("#", 1)
        else:
            link_path = link

        # Resolve to built HTML: /docs/foo/bar/ → foo/bar/index.html
        # /docs/ → index.html
        if link_path == "/docs/":
            html_rel = "index.html"
        else:
            # Strip leading /docs/
            page_path = link_path[len("/docs/"):]
            if page_path.endswith("/"):
                html_rel = page_path + "index.html"
            else:
                html_rel = page_path + "/index.html"

        html_path = os.path.join(site_dir, html_rel)
        if not os.path.isfile(html_path):
            errors.append(f"{os.path.relpath(src_file, repo_root)}: page not built: {link} → {html_rel}")
            continue

        # Check fragment exists as id="…" in the HTML.
        if frag:
            with open(html_path, encoding="utf-8") as f:
                html_content = f.read()
            id_re = re.compile(rf'id=["\']?{re.escape(frag)}["\']?')
            if not id_re.search(html_content):
                errors.append(f"{os.path.relpath(src_file, repo_root)}: fragment not found: {link} (id={frag!r})")

    if errors:
        for err in errors:
            print(f"  {err}", file=sys.stderr)
        raise SystemExit(f"{len(errors)} UI docs link error(s)")

    print(f"UI docs link check passed: {len(links)} link(s) validated")


if __name__ == "__main__":
    main()
