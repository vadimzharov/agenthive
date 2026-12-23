#!/usr/bin/env python3
"""Assert expected generated docs files are present in an OCI image archive."""
import json
import sys
import tarfile

if len(sys.argv) != 2:
    raise SystemExit("usage: check-docs-image.py IMAGE.oci.tar")

expected = {
    "app/docs/index.html",
    "app/docs/api/guides/getting-started/index.html",
    "app/docs/api/guides/conventions/index.html",
    "app/docs/api/guides/working-with-agents/index.html",
    "app/docs/api/guides/tasks/index.html",
    "app/docs/api/guides/scripting-example/index.html",
    "app/docs/api/guides/terminal-browser-shell-logs/index.html",
    "app/docs/api/index.html",
    "app/docs/reference/storage/index.html",
    "app/docs/use/external-urls/index.html",
    "app/docs/use/create-agent/index.html",
    "app/docs/reference/agent-options/index.html",
    "app/docs/search/search_index.js",
    "app/docs/js/iframe-worker-shim.js",
    "app/docs/js/iframe-worker-LICENSE.txt",
    # #432: bundled Scalar viewer for interactive API reference
    "app/docs/api/reference/index.html",
    "app/docs/js/scalar.standalone.js",
    "app/docs/js/scalar.style.css",
    "app/docs/js/scalar-LICENSE.txt",
    # #489: Markdown copies and llms.txt for agent consumption
    "app/docs/llms.txt",
    "app/docs/index.md",
    "app/docs/api/guides/getting-started.md",
    "app/docs/api/guides/conventions.md",
    "app/docs/api/guides/working-with-agents.md",
    "app/docs/api/guides/scripting-example.md",
    "app/docs/api/guides/terminal-browser-shell-logs.md",
}
with tarfile.open(sys.argv[1], "r") as image:
    index = json.load(image.extractfile("index.json"))
    descriptor = index["manifests"][0]
    manifest_path = "blobs/sha256/" + descriptor["digest"].split(":", 1)[1]
    manifest = json.load(image.extractfile(manifest_path))
    found = set()
    for layer in manifest["layers"]:
        layer_path = "blobs/sha256/" + layer["digest"].split(":", 1)[1]
        layer_data = image.extractfile(layer_path)
        with tarfile.open(fileobj=layer_data, mode="r|*") as contents:
            for member in contents:
                name = member.name.lstrip("./")
                if name in expected:
                    found.add(name)
missing = sorted(expected - found)
if missing:
    raise SystemExit("docs image is missing: " + ", ".join(missing))
print("built image contains docs index, API landing, storage page, getting-started, conventions, working-with-agents, tasks, terminal/browser/shell/logs guide, create/edit agent guide, external URLs page, offline search, local shim, Scalar viewer, llms.txt and Markdown copies")
