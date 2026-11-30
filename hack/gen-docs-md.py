#!/usr/bin/env python3
"""Generate Markdown copies and llms.txt from MkDocs nav for agent consumption.

Runs after `mkdocs build` and uses MkDocs' own loaded configuration and
file/page inventory as the authoritative source.  Only published nav pages
(excluding `exclude_docs` entries) are copied.  Source-relative paths are
preserved so that intra-doc Markdown links remain valid between copies.

Outputs:
  <site_dir>/md/<src_uri>         — Markdown copy of each nav page
  <site_dir>/llms.txt             — index with hierarchy, titles, descriptions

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

import mkdocs.config.defaults
from mkdocs.structure.files import get_files
from mkdocs.structure.nav import Navigation, Section
from mkdocs.structure.pages import Page


def load_config(config_path):
    """Load and validate MkDocs configuration."""
    cfg = mkdocs.config.defaults.DefaultConfig()
    cfg.load_file(config_path)
    if cfg.is_dirty():
        keys = ", ".join(sorted(cfg.dirty()))
        raise SystemExit(f"MkDocs config errors: {keys}")
    return cfg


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


def page_url_to_src_uri(url, pages):
    """Find the Page whose URL matches, returning its src_uri."""
    # MkDocs URLs are like "guides/getting-started/" (directory URLs).
    # src_uri is like "guides/getting-started.md".
    url_stem = url.rstrip("/").rstrip("/")
    for p in pages:
        stem = p.file.src_uri.replace(".md", "")
        if stem == url_stem:
            return p.file.src_uri
        # Root index: url = "index/" or "/", src_uri = "index.md"
        if (not url_stem or url_stem == "index") and p.file.src_uri == "index.md":
            return "index.md"
    return None


def main():
    config_path = sys.argv[1] if len(sys.argv) > 1 else "mkdocs.yml"
    cfg = load_config(config_path)

    docs_dir = cfg["docs_dir"]
    site_dir = cfg["site_dir"] or "docs-site"

    # MkDocs file inventory (already filters exclude_docs).
    files = get_files(cfg)
    file_map = {f.src_path: f for f in files}

    # Resolve the nav config to MkDocs Page/Section objects.
    nav_cfg = cfg.get("nav")
    if not nav_cfg:
        raise SystemExit("No nav configured in mkdocs.yml")

    def resolve(entry):
        if isinstance(entry, dict):
            for title, children in entry.items():
                sec = Section(title, parent=None)
                sec.children = [c for c in (resolve(ch) for ch in children) if c is not None]
                return sec
        if isinstance(entry, list):
            resolved = [resolve(e) for e in entry]
            resolved = [r for r in resolved if r is not None]
            return resolved if len(resolved) > 1 else (resolved[0] if resolved else None)
        # String: file path relative to docs_dir
        f = file_map.get(entry)
        return Page(f, cfg) if f else None

    nav_root = [resolve(e) for e in nav_cfg]
    nav_root = [n for n in nav_root if n is not None]

    # Collect nav pages (authoritative — only published, non-excluded pages).
    nav_pages = []
    for item in nav_root:
        collect_pages(item, nav_pages)

    if not nav_pages:
        raise SystemExit("No nav pages found after exclude_docs filtering")

    # ---- Generate Markdown copies ----
    md_dir = os.path.join(site_dir, "md")
    os.makedirs(md_dir, exist_ok=True)

    entries = []  # (title, description, md_rel_path)

    for page in nav_pages:
        src_path = page.file.src_path
        src_uri = page.file.src_uri  # e.g. "guides/getting-started.md"

        # Security: verify path stays inside docs_dir.
        safe_src_path(docs_dir, src_path)

        src_full = os.path.join(docs_dir, src_path)
        with open(src_full, encoding="utf-8") as f:
            content = f.read()

        # Write copy preserving source-relative path under md/.
        dest = os.path.join(md_dir, src_uri)
        os.makedirs(os.path.dirname(dest) or md_dir, exist_ok=True)
        with open(dest, "w", encoding="utf-8") as f:
            f.write(content)

        title = first_heading(content) or page.title
        desc = truncate(first_paragraph(content))
        md_rel = os.path.join("md", src_uri)
        entries.append((title, desc, md_rel))

    # ---- Generate llms.txt ----
    hierarchy = []
    for item in nav_root:
        hierarchy.extend(nav_hierarchy(item))

    # Build a lookup from URL -> entry index.
    url_to_entry = {}
    for page in nav_pages:
        url_to_entry[page.url] = page.file.src_uri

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
            src_uri = url_to_entry.get(url)
            if src_uri is None:
                continue
            md_rel = os.path.join("md", src_uri)
            # Find entry for this page
            entry_title = title
            entry_desc = ""
            for et, ed, _ in entries:
                if et == entry_title:
                    entry_desc = ed
                    break
            lines.append(f"{indent}- [{entry_title}]({md_rel})")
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
