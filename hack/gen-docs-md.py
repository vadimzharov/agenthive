#!/usr/bin/env python3
"""Generate Markdown copies and llms.txt from MkDocs nav for agent consumption.

Runs as part of `mkdocs build` (via the on_post_build hook in mkdocs_hooks.py)
or standalone after `mkdocs build` using the same MkDocs configuration.  Only
published nav pages (excluding ``exclude_docs`` entries) are copied.  Source-
relative paths are preserved directly under ``site_dir`` so that intra-doc
Markdown links remain valid between copies.

Outputs:
  <site_dir>/<src_uri>              — Markdown copy of each nav page
  <site_dir>/llms.txt               — index with hierarchy, titles, descriptions

The script is called from the Dockerfile docs-build stage where MkDocs is
already installed (pinned via requirements.lock).

Security: rejects paths or symlinks escaping docs_dir, and only copies files
that MkDocs includes (after exclude_docs filtering).  Does not leak excluded
Markdown, assets, or internal configuration.
"""

import os
import re
import stat
import sys

from mkdocs.config import load_config
from mkdocs.structure.files import get_files
from mkdocs.structure.nav import get_navigation, Section
from mkdocs.structure.pages import Page


def safe_src_path(docs_dir, src_path):
    """Reject paths that escape docs_dir (symlink or .. attack)."""
    real_docs = os.path.realpath(docs_dir)
    real_src = os.path.realpath(os.path.join(docs_dir, src_path))
    if not real_src.startswith(real_docs + os.sep) and real_src != real_docs:
        raise SystemExit(f"Rejected path escaping docs_dir: {src_path}")
    st = os.stat(real_src)
    if not stat.S_ISREG(st.st_mode):
        raise SystemExit(f"Rejected non-regular file: {src_path}")
    return real_src


def first_heading(text):
    """Extract the first H1 heading from Markdown text."""
    m = re.match(r"^#\s+(.+)$", text, re.MULTILINE)
    return m.group(1).strip() if m else ""


def first_paragraph(text):
    """Extract the first prose paragraph after the H1 heading."""
    lines = text.split("\n")
    i = 0
    if lines and lines[0].startswith("#"):
        i = 1
    while i < len(lines) and not lines[i].strip():
        i += 1
    if i < len(lines) and lines[i].startswith("```"):
        fence = lines[i][:3]
        i += 1
        while i < len(lines) and not lines[i].startswith(fence):
            i += 1
        i += 1
        while i < len(lines) and not lines[i].strip():
            i += 1
    para = []
    while i < len(lines) and lines[i].strip():
        para.append(lines[i].strip())
        i += 1
    return " ".join(para)


def truncate(s, max_len=200):
    """Truncate to max_len, breaking at a word boundary."""
    if len(s) <= max_len:
        return s
    cut = s[:max_len].rsplit(" ", 1)[0]
    return cut + "\u2026"


def collect_pages(item, out):
    """Walk a MkDocs nav tree, collecting Page objects."""
    if isinstance(item, Section):
        for child in item.children or []:
            collect_pages(child, out)
    elif isinstance(item, Page):
        out.append(item)


def nav_hierarchy(item, depth=0):
    """Return [(depth, title, url|None), ...] for the nav tree."""
    entries = []
    if isinstance(item, Section):
        entries.append((depth, item.title, None))
        for child in item.children or []:
            entries.extend(nav_hierarchy(child, depth + 1))
    elif isinstance(item, Page):
        entries.append((depth, item.title, item.url))
    return entries


def main():
    config_path = sys.argv[1] if len(sys.argv) > 1 else "mkdocs.yml"
    cfg = load_config(config_file=config_path)

    docs_dir = cfg["docs_dir"]
    site_dir = cfg["site_dir"] or "docs-site"

    # MkDocs file inventory (already filters exclude_docs).
    files = get_files(cfg)

    # Use MkDocs' own nav builder — gives us real Page/Section objects with
    # correct titles, URLs, and parent links.
    nav = get_navigation(files, cfg)

    # Collect nav pages (authoritative — only published, non-excluded pages).
    nav_pages = []
    for item in nav.items:
        collect_pages(item, nav_pages)

    if not nav_pages:
        raise SystemExit("No nav pages found after exclude_docs filtering")

    # ---- Generate Markdown copies directly under site_dir ----
    entries = []  # (title, description, src_uri)

    for page in nav_pages:
        src_path = page.file.src_path
        src_uri = page.file.src_uri  # e.g. "guides/getting-started.md"

        # Security: verify path stays inside docs_dir.
        safe_src_path(docs_dir, src_path)

        src_full = os.path.join(docs_dir, src_path)
        with open(src_full, encoding="utf-8") as f:
            content = f.read()

        # Write copy preserving source-relative path directly under site_dir.
        dest = os.path.join(site_dir, src_uri)
        os.makedirs(os.path.dirname(dest) or site_dir, exist_ok=True)
        with open(dest, "w", encoding="utf-8") as f:
            f.write(content)

        title = first_heading(content) or page.title
        desc = truncate(first_paragraph(content))
        entries.append((title, desc, src_uri))

    # ---- Generate llms.txt ----
    hierarchy = []
    for item in nav.items:
        hierarchy.extend(nav_hierarchy(item))

    # Build a lookup from URL -> src_uri using real page objects.
    url_to_src = {}
    for page in nav_pages:
        url_to_src[page.url] = page.file.src_uri

    # Build a lookup from src_uri -> (title, desc).
    src_to_entry = {s: (t, d) for t, d, s in entries}

    lines = [
        "AgentHive Documentation",
        "",
        "Published pages in navigation order.  Each entry links to a",
        "Markdown copy with relative links to sibling pages.",
        "",
    ]

    for depth, title, url in hierarchy:
        indent = "  " * depth
        if url is None:
            lines.append(f"{indent}### {title}")
            lines.append("")
        else:
            src_uri = url_to_src.get(url)
            if src_uri is None:
                continue
            # Link is relative to docs root (site_dir), not nested under md/.
            entry_title, entry_desc = src_to_entry.get(src_uri, (title, ""))
            lines.append(f"{indent}- [{entry_title}]({src_uri})")
            if entry_desc:
                lines.append(f"{indent}  {entry_desc}")
            lines.append("")

    llms = "\n".join(lines) + "\n"

    llms_path = os.path.join(site_dir, "llms.txt")
    with open(llms_path, "w", encoding="utf-8") as f:
        f.write(llms)

    print(f"Generated {len(entries)} Markdown copies and llms.txt in {site_dir}")


if __name__ == "__main__":
    main()
