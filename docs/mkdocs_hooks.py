"""Keep server-friendly directory URLs while retaining Material offline search.

Also generates Markdown copies, llms.txt, and the interactive API viewer
during ``mkdocs build`` via the ``on_post_build`` hook.  The viewer HTML
is generated from a template with the try-it build flag injected.
"""

import json
import os
import posixpath
import re
import stat
from urllib.parse import urlparse

_HEADING_ATTR_RE = re.compile(r"\s+\{#[^}]+\}\s*$", re.MULTILINE)

# Pages that moved when the docs were restructured. Each old URL gets a
# small redirect page, so bookmarks and links into older releases' docs
# (including a fragment such as #mode) keep working. Keys and values are
# directory URLs relative to the site root.
REDIRECTS = {
    "harness/": "concepts/harness/",
    "agent-lifecycle/": "concepts/agent-lifecycle/",
    "storage/": "reference/storage/",
    "admin/storage/": "reference/storage/",
    "external-urls/": "use/external-urls/",
    "guides/getting-started/": "api/guides/getting-started/",
    "guides/conventions/": "api/guides/conventions/",
    "guides/working-with-agents/": "api/guides/working-with-agents/",
    "guides/tasks/": "api/guides/tasks/",
    "guides/scripting-example/": "api/guides/scripting-example/",
    "guides/terminal-browser-shell-logs/": "api/guides/terminal-browser-shell-logs/",
    "guides/administration-api/": "api/guides/administration-api/",
}

# "Create and edit an agent" was split into a guide, an edit page and a
# reference page. It had two addresses over time, so both use this map.
_CREATE_EDIT_AGENT = {
    "": "use/create-agent/",
    "before-you-start": "use/create-agent/#before-you-start",
    "the-create-dialog": "use/create-agent/#the-create-dialog",
    "step-1-agent": "use/create-agent/#step-1-agent",
    "mode": "use/create-agent/#mode",
    "step-2-repositories": "use/create-agent/#step-2-repositories",
    "step-3-capabilities": "use/create-agent/#step-3-capabilities",
    "step-4-skills": "use/create-agent/#step-4-skills",
    "step-5-credentials": "use/create-agent/#step-5-credentials",
    "network-step": "use/create-agent/#network-step",
    "step-6-review": "use/create-agent/#step-6-review",
    "disabled-create-and-save": "use/create-agent/#disabled-create-and-save",
    "after-creating": "use/create-agent/#after-creating",
    "name": "reference/agent-options/#name",
    "tags": "reference/agent-options/#tags",
    "agent-type": "reference/agent-options/#agent-type",
    "llm-gateway": "reference/agent-options/#llm-gateway",
    "restore-from-saved-config": "reference/agent-options/#restore-from-saved-config",
    "runtime-class": "reference/agent-options/#runtime-class",
    "read-only-root-filesystem": "reference/agent-options/#read-only-root-filesystem",
    "node-scheduling": "reference/agent-options/#node-scheduling",
    "agent-image": "reference/agent-options/#agent-image",
    "storage": "reference/agent-options/#storage",
    "resources": "reference/agent-options/#resources",
    "volume-retention": "reference/agent-options/#volume-retention",
    "hostnames": "reference/agent-options/#hostnames",
    "passwords": "reference/agent-options/#passwords",
    "opencode-json": "reference/agent-options/#opencode-json",
    "environment-variables": "reference/agent-options/#environment-variables",
    "files": "reference/agent-options/#files",
    "llm-gateway-credential-names": "reference/agent-options/#llm-gateway-credential-names",
    "agent-tools-toolbox": "use/capabilities/toolbox/",
    "terminal-behavior": "use/capabilities/terminal/",
    "browser-choice": "use/capabilities/browser/",
    "build-and-sandbox-notes": "use/capabilities/docker-build/",
    "hive-preview": "use/agents/#hive-view",
    "create-from-a-backup-file": "use/agent-page/#create-from-a-backup-file",
    "edit-mode": "use/edit-agent/#edit-mode",
    "missing-credentials-and-skills": "use/edit-agent/#missing-credentials-and-skills",
}

# Pages that were split. The old page redirects each of its #fragments to
# the page and section the content moved to; any other fragment (or none)
# goes to the default target. Every mapped section must exist.
SPLIT_REDIRECTS = {
    "use/create-edit-agent/": _CREATE_EDIT_AGENT,
    "create-edit-agent/": _CREATE_EDIT_AGENT,
    "use/orchestrator-example/": {
        "": "examples/orchestrator/",
        "the-example-repository": "examples/orchestrator/#the-example-repository",
        "before-you-start": "examples/orchestrator/#before-you-start",
        "create-the-orchestrator": "examples/orchestrator/#create-the-orchestrator",
        "give-it-the-job": "examples/orchestrator/#give-it-the-job",
        "what-the-orchestrator-does": "examples/orchestrator/#what-the-orchestrator-does",
        "the-result": "examples/orchestrator/#the-result",
        "how-long-it-takes": "examples/orchestrator/#how-long-it-takes",
        "things-to-know": "examples/orchestrator/#things-to-know",
        "example-permanent-workers": "examples/permanent-workers/",
        "create-the-permanent-workers": "examples/permanent-workers/#create-the-permanent-workers",
        "give-them-work": "examples/permanent-workers/#give-them-work",
        "things-to-know-about-permanent-workers": "examples/permanent-workers/#things-to-know-about-permanent-workers",
        "example-one-ongoing-conversation-with-a-worker": "examples/permanent-workers/#one-ongoing-conversation",
    },
    "installation/": {
        "": "admin/install/",
        "before-you-start": "admin/install/#before-you-start",
        "deploying-for-real": "admin/install/#install",
        "local-accounts-authmodelocal": "admin/sign-in/#local-accounts",
        "proxy-mode-authmodeproxy": "admin/sign-in/#proxy-mode",
        "switching-authmode-on-an-existing-install": "admin/sign-in/#switching-authmode",
        "without-an-ingress-or-httproute": "admin/install/#without-an-ingress-or-httproute",
        "built-in-documentation-site": "admin/install/#the-built-in-documentation-site",
        "checking-the-install": "admin/install/#check-the-install",
        "after-installing": "admin/install/#after-installing",
        "instance-namespaces-and-buildkit-isolation": "admin/install/#namespaces-agenthive-creates",
        "upgrading": "admin/upgrade/",
        "1-read-the-release-notes": "admin/upgrade/#1-read-the-release-notes",
        "2-upgrade": "admin/upgrade/#2-upgrade",
        "3-after-the-upgrade": "admin/upgrade/#3-after-the-upgrade",
        "rolling-back": "admin/upgrade/#rolling-back",
        "backing-up": "admin/upgrade/#back-up",
        "uninstalling": "admin/upgrade/#uninstalling",
        "gateway-api-and-the-default-networkpolicy": "admin/network/#ciliums-gateway-api",
    },
    "security/": {
        "": "concepts/security-model/",
        "security-notes": "concepts/security-model/",
        "per-component-privilege-table": "reference/security/#per-component-privilege-table",
        "namespaces-and-pod-security-admission": "reference/security/#namespaces-and-pod-security-admission",
        "agenthive-rbac-and-compromise-impact": "reference/security/#agenthive-rbac-and-compromise-impact",
        "built-in-documentation-access": "reference/security/#built-in-documentation-access",
        "api-key-threat-model": "reference/security/#api-key-threat-model",
        "audit-log": "reference/security/#audit-log",
        "see-also": "reference/security/#see-also",
        "finished-task-workspace-helper": "reference/security/#finished-task-workspace-helper",
    },
    "ui-guide/": {
        "": "use/",
        "path-urls": "use/#find-your-way-around",
        "multi-user": "admin/users-and-access/#multi-user",
        "logging-in-local-mode": "admin/users-and-access/#logging-in-local-mode",
        "proxy-mode-sidebar": "admin/users-and-access/#proxy-mode-sidebar",
        "non-admin-users": "admin/users-and-access/#non-admin-users",
        "agents": "use/agents/",
        "owners-and-visibility-authmodelocal-proxy": "admin/users-and-access/#owners-and-visibility",
        "change-owner": "admin/users-and-access/#change-owner",
        "owner-banner": "admin/users-and-access/#owner-banner",
        "task-instances": "use/tasks/#task-agents",
        "finished-task-workspace": "use/tasks/#finished-task-workspace",
        "show-finished-tasks": "use/tasks/#show-finished-tasks",
        "tasks-on-persistent-agents": "use/tasks/#tasks-on-persistent-agents",
        "stopping-and-starting-agents": "use/agents/#stopping-and-starting-agents",
        "phase-badge": "use/agents/#phase-badge",
        "staying-up-to-date": "use/agents/#staying-up-to-date",
        "hive-view": "use/agents/#hive-view",
        "creating-an-instance": "use/create-agent/#the-create-dialog",
        "step-1-agent": "use/create-agent/#step-1-agent",
        "step-2-repositories": "use/create-agent/#step-2-repositories",
        "step-3-capabilities": "use/create-agent/#step-3-capabilities",
        "step-4-skills": "use/create-agent/#step-4-skills",
        "step-5-credentials": "use/create-agent/#step-5-credentials",
        "step-6-review": "use/create-agent/#step-6-review",
        "disabled-create-and-save": "use/create-agent/#disabled-create-and-save",
        "hive-preview": "use/agents/#hive-view",
        "editing-an-instance": "use/edit-agent/#edit-mode",
        "editing-opencodejson": "reference/agent-options/#opencode-json",
        "missing-credentials-and-skills": "use/edit-agent/#missing-credentials-and-skills",
        "toolbox-on-or-off": "use/capabilities/toolbox/",
        "browser-and-headless-browser-in-task-mode": "use/tasks/#how-a-task-agent-differs",
        "volume-retention": "reference/agent-options/#volume-retention",
        "hostnames": "reference/agent-options/#hostnames",
        "field-gating-for-non-admin-users": "admin/users-and-access/#field-gating-for-non-admin-users",
        "working-with-an-instance": "use/agent-page/",
        "scrolling-and-copying-in-the-tty": "use/agent-page/#scrolling-and-copying-in-the-tty",
        "harness": "admin/harness-page/",
        "capabilities-catalog": "admin/harness-page/#capabilities-catalog",
        "capability-detail": "admin/harness-page/#capability-detail",
        "definition-tab-extensions": "admin/harness-page/#definition-tab-extensions",
        "namespace-defaults-admins-only": "admin/harness-page/#namespace-defaults",
        "toolbox": "admin/harness-page/#toolbox",
        "skills": "admin/harness-page/#skills",
        "credentials": "use/credentials/#credentials",
        "credentials-in-multi-user-mode": "use/credentials/#credentials-in-multi-user-mode",
        "api-keys": "use/api-keys/",
        "repositories": "use/credentials/#repositories",
        "repositories-in-multi-user-mode": "use/credentials/#repositories-in-multi-user-mode",
        "saved-configs": "use/credentials/#saved-configs",
        "saved-configs-in-multi-user-mode": "use/credentials/#saved-configs-in-multi-user-mode",
        "settings": "admin/settings/",
    },
}

_REDIRECT_TEMPLATE = """<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Moved</title>
<meta name="robots" content="noindex">
<link rel="canonical" href="{target}">
<meta http-equiv="refresh" content="0; url={target}">
<script>location.replace("{target}" + location.hash);</script>
</head>
<body><p>This page moved to <a href="{target}">{target}</a>.</p></body>
</html>
"""

# No meta refresh here: it would fire before the script could pick the
# section. Browsers without JavaScript get the link list instead.
_SPLIT_REDIRECT_TEMPLATE = """<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Moved</title>
<meta name="robots" content="noindex">
<link rel="canonical" href="{default}">
<script>
var map = {mapping};
var key = decodeURIComponent(location.hash.slice(1));
location.replace(map[key] || ("{default}" + location.hash));
</script>
</head>
<body><p>This page was split. Its content is now at <a href="{default}">{default}</a>.</p></body>
</html>
"""

_ID_RE = re.compile(r'\bid="([^"]+)"')


def _check_target(site_dir, old, new):
    path, _, frag = new.partition("#")
    page = os.path.join(site_dir, path, "index.html")
    if not os.path.isfile(page):
        raise RuntimeError(f"Redirect target {new} (from {old}) is not a built page")
    if frag:
        with open(page, encoding="utf-8") as f:
            if frag not in _ID_RE.findall(f.read()):
                raise RuntimeError(f"Redirect target {new} (from {old}) has no #{frag}")


def _relative(old, new):
    path, _, frag = new.partition("#")
    rel = posixpath.relpath(path or ".", old) + "/"
    return rel + ("#" + frag if frag else "")


def _write_redirects(site_dir):
    """Write a redirect page at each old URL in REDIRECTS and SPLIT_REDIRECTS.

    Targets are relative, so the same pages work under /docs/ in the app
    and under a project prefix on GitHub Pages.
    """
    pages = {}
    for old, new in REDIRECTS.items():
        _check_target(site_dir, old, new)
        pages[old] = _REDIRECT_TEMPLATE.format(target=_relative(old, new))
    for old, sections in SPLIT_REDIRECTS.items():
        for frag, new in sections.items():
            _check_target(site_dir, old + ("#" + frag if frag else ""), new)
        mapping = {frag: _relative(old, new) for frag, new in sections.items() if frag}
        pages[old] = _SPLIT_REDIRECT_TEMPLATE.format(
            default=_relative(old, sections[""]),
            mapping=json.dumps(mapping, sort_keys=True),
        )
    for old, html in pages.items():
        dest = os.path.join(site_dir, old, "index.html")
        if os.path.exists(dest):
            raise RuntimeError(f"Redirect for {old} would overwrite a real page")
        os.makedirs(os.path.dirname(dest), exist_ok=True)
        with open(dest, "w", encoding="utf-8") as f:
            f.write(html)


def on_config(config):
    # Material's offline plugin disables directory URLs for file:// browsing.
    # AgentHive serves the site over HTTP and owns /docs/api/ as a stable path.
    config.use_directory_urls = True
    site_url = os.environ.get("AGENTHIVE_DOCS_SITE_URL", "https://docs.invalid/docs/")
    config.site_url = site_url
    # Material's offline plugin renders these URLs verbatim in every page.
    # Use the mount path for the built-in app and project path for Pages.
    base_path = urlparse(site_url).path.rstrip("/")
    config.extra["polyfills"] = [
        f"{base_path}/js/iframe-worker-shim.js?iframe-worker"
    ]
    return config


def _is_dir_ancestor(candidate, root):
    return (candidate == root or
            candidate.startswith(root + os.sep) or
            candidate.startswith(root + "\\\\"))


def _load_embedded_spec():
    """Load the explicitly supplied OpenAPI YAML as JSON for static Pages."""
    import json
    import yaml

    spec_yaml = os.environ.get("AGENTHIVE_OPENAPI_SPEC")
    if not spec_yaml:
        raise RuntimeError(
            "Static API viewer build requires AGENTHIVE_OPENAPI_SPEC to name "
            "the checked-in OpenAPI YAML input"
        )
    if not os.path.isfile(spec_yaml):
        raise RuntimeError(f"OpenAPI spec build input does not exist: {spec_yaml}")
    try:
        with open(spec_yaml, encoding="utf-8") as f:
            spec_data = yaml.safe_load(f)
        if not isinstance(spec_data, dict) or not isinstance(spec_data.get("paths"), dict):
            raise ValueError("expected an OpenAPI object with a paths mapping")
        return json.dumps(spec_data, separators=(",", ":"))
    except Exception as exc:
        raise RuntimeError(f"Could not include OpenAPI spec from {spec_yaml}: {exc}") from exc


def _generate_viewer(docs_dir, site_dir):
    """Generate the interactive API viewer HTML from a template.

    Reads ``docs/api/reference.html.template`` and injects:
    - ``ASSET_BASE`` and ``SPEC_URL``: mode-specific, base-path-safe URLs.
    - ``TRY_IT_ENABLED``: ``true`` for built-in, ``false`` for Pages.

    * Built-in docs (live instance): try-it enabled, fetches spec from
      ``/api/openapi.json``, base path is empty.
    * GitHub Pages static build: try-it disabled, spec emitted as a JSON asset,
      with relative paths that preserve project prefixes.
    """
    template_path = os.path.join(docs_dir, "api", "reference.html.template")
    if not os.path.isfile(template_path):
        return

    with open(template_path, encoding="utf-8") as f:
        template = f.read()

    # Default: try-it enabled for the built-in docs on a live instance.
    # GitHub Pages builds set AGENTHIVE_DOCS_TRY_IT=0 to disable it.
    try_it = os.environ.get("AGENTHIVE_DOCS_TRY_IT", "1")
    enabled = "true" if try_it not in ("0", "false", "") else "false"

    # The viewer is at api/reference/index.html. Relative paths preserve a
    # GitHub Pages project prefix; built-in paths point at the live app routes.
    if enabled == "false":
        asset_base = "../../js"
        spec_url = "../../api/openapi.json"
    else:
        asset_base = "/docs/js"
        spec_url = "/api/openapi.json"

    # Keep spec data out of inline script context. Pages gets a separate JSON
    # asset; built-in mode fetches the same-origin API endpoint.
    if enabled == "false":
        spec_json = _load_embedded_spec()
        spec_path = os.path.join(site_dir, "api", "openapi.json")
        os.makedirs(os.path.dirname(spec_path), exist_ok=True)
        with open(spec_path, "w", encoding="utf-8") as f:
            f.write(spec_json)

    # Build the Scalar data-configuration JSON.  Using `sources` (not the
    # deprecated `spec: { url }`) so the document slug is derived from
    # info.title and the introduction + sidebar render on load.
    import json as _json
    scalar_config = _json.dumps({
        "sources": [{"url": spec_url, "default": True}],
        "proxyUrl": None,
        "documentDownloadType": "none",
        "hideTestRequestButton": enabled == "false",
        "isEditable": False,
        "agent": {"disabled": True},
        "telemetry": False,
        "showDeveloperTools": "never",
    }, separators=(",", ":"))

    html = template
    html = html.replace("{{ASSET_BASE}}", asset_base)
    html = html.replace("{{SCALAR_CONFIG}}", scalar_config)

    dest_dir = os.path.join(site_dir, "api", "reference")
    os.makedirs(dest_dir, exist_ok=True)
    dest = os.path.join(dest_dir, "index.html")
    with open(dest, "w", encoding="utf-8") as f:
        f.write(html)


def on_post_build(config):
    """Generate Markdown copies and llms.txt after the HTML build."""
    # Guard against being invoked with hooks path from inside a checkout.
    docs_dir = config["docs_dir"]
    site_dir = config["site_dir"] or "docs-site"

    # Resolve docs_dir to an absolute path for safety checks.
    if not os.path.isabs(docs_dir):
        docs_dir = os.path.abspath(docs_dir)
    if not os.path.isabs(site_dir):
        site_dir = os.path.abspath(site_dir)

    real_docs = os.path.realpath(docs_dir)

    # Import MkDocs structures — only available when mkdocs is installed.
    try:
        from mkdocs.structure.files import get_files
        from mkdocs.structure.nav import get_navigation, Section
        from mkdocs.structure.pages import Page
    except ImportError:
        return

    files = get_files(config)
    nav = get_navigation(files, config)

    # Use MkDocs' own exclude_docs matcher (GitIgnoreSpec).
    exclude_spec = config.get("exclude_docs")

    def _is_excluded(src_path):
        if exclude_spec is not None:
            return exclude_spec.match_file(src_path)
        return False

    # Collect nav pages, filtering out excluded sources.
    nav_pages = []

    def _collect(item):
        if isinstance(item, Section):
            for child in item.children or []:
                _collect(child)
        elif isinstance(item, Page):
            if not _is_excluded(item.file.src_path):
                nav_pages.append(item)

    for item in nav.items:
        _collect(item)

    if not nav_pages:
        return

    # --- helpers ---
    def _first_heading(text):
        m = re.match(r"^#\s+(.+)$", text, re.MULTILINE)
        return m.group(1).strip() if m else ""

    def _first_paragraph(text):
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

    def _truncate(s, max_len=200):
        if len(s) <= max_len:
            return s
        cut = s[:max_len].rsplit(" ", 1)[0]
        return cut + "\u2026"

    def _safe_src(src_path):
        real_src = os.path.realpath(os.path.join(docs_dir, src_path))
        if not _is_dir_ancestor(real_src, real_docs):
            raise RuntimeError(f"Rejected path escaping docs_dir: {src_path}")
        st = os.stat(real_src)
        if not stat.S_ISREG(st.st_mode):
            raise RuntimeError(f"Rejected non-regular file: {src_path}")
        return real_src

    # --- generate Markdown copies ---
    entries = []  # (title, desc, src_uri)

    for page in nav_pages:
        src_path = page.file.src_path
        src_uri = page.file.src_uri

        _safe_src(src_path)

        src_full = os.path.join(docs_dir, src_path)
        with open(src_full, encoding="utf-8") as f:
            content = f.read()

        dest = os.path.join(site_dir, src_uri)
        os.makedirs(os.path.dirname(dest) or site_dir, exist_ok=True)
        # Strip trailing {#id} attribute lists from headings so copies
        # and llms.txt don't expose MkDocs-specific markup.
        stripped = _HEADING_ATTR_RE.sub("", content)
        with open(dest, "w", encoding="utf-8") as f:
            f.write(stripped)

        title = _first_heading(content) or page.title
        desc = _truncate(_first_paragraph(content))
        entries.append((title, desc, src_uri))

    # --- generate llms.txt ---
    url_to_src = {page.url: page.file.src_uri for page in nav_pages}
    src_to_entry = {s: (t, d) for t, d, s in entries}

    def _nav_hierarchy(item, depth=0):
        out = []
        if isinstance(item, Section):
            out.append((depth, item.title, None))
            for child in item.children or []:
                out.extend(_nav_hierarchy(child, depth + 1))
        elif isinstance(item, Page):
            out.append((depth, item.title, item.url))
        return out

    hierarchy = []
    for item in nav.items:
        hierarchy.extend(_nav_hierarchy(item))

    lines = [
        "AgentHive",
        "Control plane for running coding-agent instances as per-tenant Helm releases in Kubernetes.",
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
            entry_title, entry_desc = src_to_entry.get(src_uri, (title, ""))
            if entry_desc:
                lines.append(f"{indent}- [{entry_title}]({src_uri}) — {entry_desc}")
            else:
                lines.append(f"{indent}- [{entry_title}]({src_uri})")
            lines.append("")

    lines.extend([
        "### API specification",
        "",
        "- [OpenAPI specification](../api/openapi.json) — machine-readable JSON served only by your AgentHive installation; this relative link resolves from `/docs/llms.txt` to `/api/openapi.json` on a live instance, and does not work on the static GitHub Pages documentation site.",
       "- [Interactive API reference viewer](api/reference/) — bundled Scalar viewer with the same spec; \"Try it\" works on live instances with your session cookie or an API key, and is disabled on the static GitHub Pages copy.",
        "",
    ])

    llms_path = os.path.join(site_dir, "llms.txt")
    with open(llms_path, "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")

    # --- generate interactive API viewer HTML ---
    _generate_viewer(docs_dir, site_dir)

    # --- redirect pages for moved URLs ---
    _write_redirects(site_dir)

    # Material copies its default favicon even when mkdocs.yml sets our
    # own (assets/logo.svg); nothing links to it, so leave it out.
    if config["theme"].get("favicon") != "assets/images/favicon.png":
        default_favicon = os.path.join(site_dir, "assets", "images", "favicon.png")
        if os.path.isfile(default_favicon):
            os.remove(default_favicon)

    print(f"Generated {len(entries)} Markdown copies, llms.txt, and API viewer in {site_dir}")
