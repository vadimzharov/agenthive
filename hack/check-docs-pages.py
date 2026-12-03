#!/usr/bin/env python3
"""Check generated documentation URLs under a hosted base path."""

import argparse
import re
from html.parser import HTMLParser
from pathlib import Path
import tempfile
from urllib.parse import unquote, urlsplit


class Links(HTMLParser):
    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.urls = []
        self.images = []
        self.attrs_by_url = {}

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        for key in ("href", "src"):
            value = attrs.get(key, "")
            if value:
                self.urls.append((tag, key, value))
                self.attrs_by_url.setdefault(value, []).extend(
                    (name, item) for name, item in attrs.items() if name != key
                )
                if tag == "img" and key == "src":
                    self.images.append(value)
        srcset = attrs.get("srcset", "")
        for candidate in srcset.split(","):
            value = candidate.strip().split(" ", 1)[0]
            if value:
                self.urls.append((tag, "srcset", value))
                if tag == "img":
                    self.images.append(value)


def check(site: Path, prefix: str):
    site = site.resolve()
    prefix = "/" + prefix.strip("/") + "/"
    html_files = sorted(site.rglob("*.html"))
    if not html_files:
        raise ValueError(f"no HTML files found in {site}")

    references = set()
    errors = []
    required = ["index.html", "api/guides/getting-started/index.html",
                "api/reference/index.html", "404.html", "search/search_index.json"]
    for rel in required:
        if not (site / rel).is_file():
            errors.append(f"required page missing: {rel}")

    for page in html_files:
        parser = Links()
        parser.feed(page.read_text(encoding="utf-8"))
        for tag, attr, value in parser.urls:
            parsed = urlsplit(value)
            if parsed.scheme in ("data", "mailto", "tel", "javascript") or value.startswith("#"):
                continue
            if parsed.scheme in ("http", "https"):
                rel = " ".join(
                    attr_value for attr_name, attr_value in
                    parser.attrs_by_url.get(value, []) if attr_name == "rel"
                )
                is_resource = attr in ("src", "srcset") or (
                    tag == "link" and attr == "href" and
                    any(token in rel.split() for token in ("stylesheet", "preload", "icon"))
                )
                if is_resource:
                    errors.append(f"external resource in {page.relative_to(site)}: {value}")
                continue
            if value.startswith("//"):
                errors.append(f"protocol-relative URL in {page.relative_to(site)}: {value}")
                continue
            path = unquote(parsed.path)
            if not path:
                continue
            if path.startswith("/"):
                if path == prefix[:-1] or path == prefix:
                    target = site / "index.html"
                elif path.startswith(prefix):
                    target = site / path[len(prefix):]
                else:
                    errors.append(f"root-absolute URL outside {prefix} in {page.relative_to(site)}: {value}")
                    continue
            else:
                target = page.parent / path
            target = target.resolve()
            if site not in target.parents and target != site:
                errors.append(f"URL escapes build in {page.relative_to(site)}: {value}")
                continue
            if target.is_dir():
                target = target / "index.html"
            if not target.is_file():
                errors.append(f"unresolved URL in {page.relative_to(site)}: {value}")
            else:
                references.add(target)

    for stylesheet in site.rglob("*.css"):
        css = stylesheet.read_text(encoding="utf-8", errors="replace")
        if re.search(r"url\(\s*['\"]?https?://|@import\s+['\"]https?://", css, re.I):
            errors.append(f"external resource in stylesheet {stylesheet.relative_to(site)}")

    images = [p for p in site.rglob("*") if p.is_file() and p.suffix.lower() in
              (".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg")]
    unused = [p.relative_to(site) for p in images if p.resolve() not in references]
    if unused:
        errors.extend(f"unreferenced image in build: {p}" for p in unused)
    if errors:
        raise ValueError("\n".join(errors))


def negative_check():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        (root / "index.html").write_text('<a href="/docs/missing.html">broken</a>')
        for rel in ("api/guides/getting-started/index.html", "api/reference/index.html", "404.html"):
            target = root / rel
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text("<html></html>")
        try:
            check(root, "/agenthive/")
        except ValueError as exc:
            if "root-absolute URL outside /agenthive/" not in str(exc):
                raise
        else:
            raise ValueError("negative check accepted a broken root-absolute /docs/ URL")
    print("negative check: broken root-absolute /docs/ reference rejected as expected")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("site_dir", nargs="?", type=Path)
    parser.add_argument("--prefix")
    parser.add_argument("--negative", action="store_true")
    args = parser.parse_args()
    if args.negative:
        negative_check()
    if args.site_dir:
        if not args.prefix:
            parser.error("--prefix is required with site_dir")
        check(args.site_dir, args.prefix)
        print(f"base-path check passed: {args.prefix}")


if __name__ == "__main__":
    main()
