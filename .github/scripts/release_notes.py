#!/usr/bin/env python3
"""Build the GitHub Release notes for one release tag (issue #78).

Usage: release_notes.py <tag> [--repo owner/name] [--no-pr-bodies]

Prints Markdown to stdout. Run from a full clone (all tags fetched). The
release workflow pipes it into `gh release create --notes-file`; you can run
it locally to preview the notes for a tag.

What it does, and why it doesn't use `gh release create --generate-notes`:

- Base tag: the previous release of the SAME kind. App tags (vX.Y.Z) and
  each independently released image tag stream have separate tag histories,
  and GitHub's generator just takes the nearest earlier tag of either kind.
  A stable release also skips pre-releases, so v0.2.0 is compared with v0.1.0, not
  with v0.2.0-rc.1.
- Changes are grouped by the Conventional Commit type of each commit
  subject. PRs are squash-merged, so on main a subject is the PR title plus
  "(#NN)". Each image release lists only commits touching its image
  directories.
- Upgrade notes come from three places: release-notes/<tag>.md at the tag
  (hand-written in the release PR, optional), the "Upgrade notes" section
  of each PR body (see AGENTS.md), and the list of breaking ("!") changes.
- App releases get a collapsed diff of charts/agenthive/values.yaml.
"""
import argparse
import json
import os
import re
import subprocess
import sys
import time

APP_PREFIX = "v"
TOOLS_PREFIX = "agent-tools-v"
RUNTIME_PREFIX = "agent-runtime-v"
BROWSER_PREFIX = "browser-v"
CODE_SERVER_PREFIX = "code-server-v"
# Image tags only list commits that touched their own directory.
IMAGE_PATHS = {
    TOOLS_PREFIX: ("agents/agent-tools/",),
    RUNTIME_PREFIX: ("agents/agent-runtime/",),
    BROWSER_PREFIX: ("agents/browser/", "agents/browser-headless/"),
    CODE_SERVER_PREFIX: ("agents/code-server/",),
}
VALUES_PATH = "charts/agenthive/values.yaml"

SEMVER = re.compile(r"^(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?$")
CONVENTIONAL = re.compile(r"^(?P<type>[a-zA-Z]+)(?:\((?P<scope>[^)]*)\))?(?P<bang>!)?:\s*(?P<desc>.+)$")
PR_REF = re.compile(r"\s*\(#(\d+)\)\s*$")
UPGRADE_HEADING = re.compile(r"^(#{1,6})\s*upgrade notes\s*:?\s*$", re.I)
FENCE = re.compile(r"^ {0,3}(`{3,}|~{3,})")
EMPTY_NOTE = re.compile(r"^(none|n/?a|no|-+|nothing)\b", re.I)
# Lines that end an "Upgrade notes" section even without a heading: agent PR
# bodies follow it with a "Docs: ..." line (AGENTS.md step 6) and a
# "Generated with" footer (issue #88).
SECTION_END = re.compile(r"^(🤖\s*Generated with|Co-Authored-By:|Docs( follow-up)?:|(-{3,}|\*{3,}|_{3,})\s*$)", re.I)

GROUPS = [
    ("feat", "Features"),
    ("fix", "Fixes"),
    ("perf", "Fixes"),
    ("docs", "Documentation"),
]
OTHER = "Other changes"


def git(*args):
    return subprocess.run(["git", *args], check=True, capture_output=True, text=True).stdout


def kind_of(tag):
    # Order matters: "agent-tools-v1.0.0" doesn't start with "v", but check
    # the longer prefix first anyway in case that ever changes.
    for prefix in sorted(IMAGE_PATHS, key=len, reverse=True):
        if tag.startswith(prefix):
            return prefix
    if tag.startswith(APP_PREFIX):
        return APP_PREFIX
    sys.exit(f"tag {tag!r} is none of {APP_PREFIX}X.Y.Z, " + ", ".join(f"{p}X.Y.Z" for p in IMAGE_PATHS))


def parse_version(tag, prefix):
    m = SEMVER.match(tag[len(prefix):])
    if not m:
        return None
    major, minor, patch, pre = m.groups()
    return (int(major), int(minor), int(patch), pre)


def version_key(v):
    """Sort key following SemVer precedence: a pre-release sorts before its
    release, and pre-release identifiers compare numerically when numeric."""
    major, minor, patch, pre = v
    if pre is None:
        return (major, minor, patch, 1, ())
    ids = tuple((0, int(p), "") if p.isdigit() else (1, 0, p) for p in pre.split("."))
    return (major, minor, patch, 0, ids)


def previous_tag(tag):
    prefix = kind_of(tag)
    current = parse_version(tag, prefix)
    if current is None:
        sys.exit(f"tag {tag!r} isn't {prefix}X.Y.Z[-pre]")
    stable = current[3] is None
    best = None
    for t in git("tag", "--list", prefix + "*").split():
        if t == tag or kind_of(t) != prefix:
            continue
        v = parse_version(t, prefix)
        if v is None or (stable and v[3] is not None):
            continue
        if version_key(v) >= version_key(current):
            continue
        if best is None or version_key(v) > version_key(best[1]):
            best = (t, v)
    return best[0] if best else None


def commits(base, tag, prefix):
    rng = f"{base}..{tag}" if base else tag
    args = ["log", "--format=%H%x00%s%x00%b%x1e", rng]
    if prefix in IMAGE_PATHS:
        args += ["--", *IMAGE_PATHS[prefix]]
    out = []
    for rec in git(*args).split("\x1e"):
        rec = rec.strip("\n")
        if not rec:
            continue
        sha, subject, body = (rec.split("\x00") + ["", ""])[:3]
        out.append((sha, subject.strip(), body))
    return out


def classify(subject, body):
    pr = None
    m = PR_REF.search(subject)
    if m:
        pr = int(m.group(1))
        subject = subject[: m.start()]
    c = CONVENTIONAL.match(subject)
    if not c:
        return {"type": None, "scope": None, "desc": subject, "breaking": False, "pr": pr}
    breaking = bool(c.group("bang")) or "BREAKING CHANGE:" in body or "BREAKING-CHANGE:" in body
    return {"type": c.group("type").lower(), "scope": c.group("scope"), "desc": c.group("desc"), "breaking": breaking, "pr": pr}


def in_code_block(lines):
    """For each line, whether it belongs to a fenced code block (``` or ~~~,
    the fence lines included). A block closes on a fence of the same character
    at least as long as the opening one; an unclosed block runs to the end."""
    flags, fence = [], None
    for line in lines:
        m = FENCE.match(line)
        if fence is None:
            if m:
                fence = m.group(1)
            flags.append(fence is not None)
        else:
            flags.append(True)
            if m and m.group(1)[0] == fence[0] and len(m.group(1)) >= len(fence) and not line.strip()[len(m.group(1)):].strip():
                fence = None
    return flags


def upgrade_section(body):
    """The text under an "Upgrade notes" heading, up to the next heading of the
    same or a higher level, or a SECTION_END line (footer, "Docs:" line,
    horizontal rule). HTML comments (template placeholders) and sections whose
    first paragraph starts with "None"/"N/A" count as empty. Lines inside fenced
    code blocks are never headings or section ends: a `# comment` in a ```sh
    block must not cut the section off and leave the fence open."""
    lines = (body or "").replace("\r\n", "\n").split("\n")
    fenced = in_code_block(lines)
    for i, line in enumerate(lines):
        m = None if fenced[i] else UPGRADE_HEADING.match(line.strip())
        if not m:
            continue
        level = len(m.group(1))
        section = []
        for j in range(i + 1, len(lines)):
            nxt = lines[j]
            if not fenced[j]:
                h = re.match(r"^(#{1,6})\s", nxt.strip())
                if (h and len(h.group(1)) <= level) or SECTION_END.match(nxt.strip()):
                    break
            section.append(nxt)
        text = re.sub(r"<!--.*?-->", "", "\n".join(section), flags=re.S).strip()
        first_paragraph = text.split("\n\n", 1)[0].strip()
        if not text or EMPTY_NOTE.match(first_paragraph):
            return ""
        return text
    return ""


def pr_body(repo, number, attempts=3):
    """A PR's body via gh. Retried, since a transient API error here would
    silently drop that PR's upgrade notes from the release."""
    err = None
    for attempt in range(attempts):
        try:
            out = subprocess.run(
                ["gh", "pr", "view", str(number), "--repo", repo, "--json", "body"],
                check=True, capture_output=True, text=True,
            ).stdout
            return json.loads(out).get("body") or ""
        except FileNotFoundError as e:
            err = e
            break  # no gh at all: retrying won't help
        except (subprocess.CalledProcessError, json.JSONDecodeError) as e:
            err = e
            time.sleep(2 * (attempt + 1))
    print(f"warning: couldn't read PR #{number}, its upgrade notes are missing: {err}", file=sys.stderr)
    return ""


def entry(c):
    scope = f"**{c['scope']}:** " if c["scope"] else ""
    ref = f" (#{c['pr']})" if c["pr"] else f" ({c['sha'][:7]})"
    return f"- {scope}{c['desc']}{ref}"


def file_at(tag, path):
    try:
        return git("show", f"{tag}:{path}")
    except subprocess.CalledProcessError:
        return None


def readme_images_table(tag):
    """Extract the Images markdown table from agents/agent-tools/README.md at a tag.
    Returns just the table rows (header, separator, data rows), no surrounding text."""
    readme = file_at(tag, "agents/agent-tools/README.md")
    if not readme:
        return None
    lines = readme.split("\n")
    # Find "## Images" heading, then capture the table that follows.
    in_table = False
    table = []
    for line in lines:
        if line.strip() == "## Images":
            continue  # skip the heading itself
        if not in_table and line.strip() == "":
            continue  # skip blank lines before the table
        if not in_table and line.startswith("|"):
            in_table = True
        if in_table:
            if line.startswith("|"):
                table.append(line)
            else:
                break  # non-table line ends the table
    if len(table) < 3:
        return None
    return "\n".join(table)


def build(tag, repo, fetch_pr_bodies=True):
    prefix = kind_of(tag)
    base = previous_tag(tag)
    out = []

    intro = file_at(tag, f"release-notes/{tag}.md")
    if intro and intro.strip():
        out += [intro.strip(), ""]

    if base is None:
        if not out:
            out = ["First release."]
        return "\n".join(out).strip() + "\n"

    items = []
    for sha, subject, body in commits(base, tag, prefix):
        c = classify(subject, body)
        if c["type"] == "chore" and (c["scope"] or "").lower() == "release":
            continue  # the release PR itself
        c["sha"] = sha
        items.append(c)

    notes = []
    breaking = [c for c in items if c["breaking"]]
    for c in items:
        if not c["pr"] or not fetch_pr_bodies:
            continue
        text = upgrade_section(pr_body(repo, c["pr"]))
        if text:
            notes.append((c, text))

    if breaking or notes:
        out += ["## ⚠️ Upgrade notes", ""]
        if breaking:
            out += ["**Breaking changes:**", ""] + [entry(c) for c in breaking] + [""]
        for c, text in notes:
            out += [f"### {c['desc']} (#{c['pr']})", "", text, ""]

    if prefix == APP_PREFIX:
        diff = git("diff", base, tag, "--", VALUES_PATH)
        if diff.strip():
            out += [
                "## Chart values changes", "",
                f"`{VALUES_PATH}` changed since {base}. Check any of these keys you set in your own values file.", "",
                "<details><summary>Diff</summary>", "", "```diff", diff.rstrip("\n"), "```", "", "</details>", "",
            ]

    grouped = {}
    for c in items:
        title = dict(GROUPS).get(c["type"], OTHER)
        grouped.setdefault(title, []).append(c)
    order = []
    for _, title in GROUPS + [(None, OTHER)]:
        if title not in order:
            order.append(title)
    if items:
        out += ["## Changes", ""]
        for title in order:
            if grouped.get(title):
                out += [f"### {title}", ""] + [entry(c) for c in grouped[title]] + [""]
    else:
        out += ["No changes since the previous release.", ""]

    if prefix == TOOLS_PREFIX:
        table = readme_images_table(tag)
        if table:
            out += ["## Toolbox images", "", table, ""]

    out += [f"**Full changelog:** https://github.com/{repo}/compare/{base}...{tag}"]
    return "\n".join(out).strip() + "\n"


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("tag")
    ap.add_argument("--repo", default=os.environ.get("GITHUB_REPOSITORY", "vadimzharov/agenthive"))
    ap.add_argument("--no-pr-bodies", action="store_true", help="don't call gh to read PR bodies (offline preview)")
    a = ap.parse_args()
    sys.stdout.write(build(a.tag, a.repo, fetch_pr_bodies=not a.no_pr_bodies))


if __name__ == "__main__":
    main()
