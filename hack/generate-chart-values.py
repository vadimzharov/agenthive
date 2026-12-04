#!/usr/bin/env python3
"""Generate the published AgentHive chart values tables from values.yaml."""

import argparse
from pathlib import Path

import yaml


ROOT = Path(__file__).resolve().parent.parent
VALUES = ROOT / "charts/agenthive/values.yaml"
PAGE = ROOT / "docs/reference/chart-values.md"
START = "<!-- generated-values:start -->"
END = "<!-- generated-values:end -->"


def scalar(value):
    if isinstance(value, (dict, list)):
        return f"`{yaml.safe_dump(value, default_flow_style=True).strip()}`"
    if value is None:
        return "`null`"
    if isinstance(value, bool):
        return f"`{str(value).lower()}`"
    if isinstance(value, (int, float)):
        return f"`{value}`"
    if value == "":
        return "*(empty)*"
    if isinstance(value, str) and value.startswith("ghcr.io/"):
        return "*the chart's default image repository*"
    return f"`{value}`"


def leaves(value, prefix=""):
    if isinstance(value, dict) and value:
        for key, child in value.items():
            yield from leaves(child, f"{prefix}.{key}" if prefix else str(key))
    else:
        yield prefix, value


def generated(values):
    lines = []
    for group, contents in values.items():
        lines.extend([f"### `{group}`", "", "| Value | Default |", "|---|---|"])
        for key, value in leaves(contents, str(group)):
            lines.append(f"| `{key}` | {scalar(value)} |")
        lines.append("")
    return "\n".join(lines).rstrip()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true", help="fail if the page is out of date")
    args = parser.parse_args()
    page = PAGE.read_text()
    if page.count(START) != 1 or page.count(END) != 1:
        raise SystemExit(f"{PAGE.relative_to(ROOT)} must contain one generated-values marker pair")
    before, rest = page.split(START, 1)
    _, after = rest.split(END, 1)
    expected = before + START + "\n\n" + generated(yaml.safe_load(VALUES.read_text())) + "\n\n" + END + after
    if args.check:
        if page != expected:
            raise SystemExit("chart values reference is out of date; run hack/generate-chart-values.py")
    else:
        PAGE.write_text(expected)


if __name__ == "__main__":
    main()
