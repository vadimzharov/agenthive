"""Tests for release_notes.py. Run: python3 -m unittest discover -s .github/scripts"""
import os
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import release_notes as rn  # noqa: E402


class VersionOrder(unittest.TestCase):
    def key(self, tag):
        return rn.version_key(rn.parse_version(tag, "v"))

    def test_prerelease_sorts_before_release(self):
        self.assertLess(self.key("v0.2.0-rc.1"), self.key("v0.2.0"))
        self.assertLess(self.key("v0.2.0-rc.2"), self.key("v0.2.0-rc.10"))
        self.assertLess(self.key("v0.1.9"), self.key("v0.2.0-rc.1"))
        self.assertLess(self.key("v0.9.0"), self.key("v0.10.0"))


class Classify(unittest.TestCase):
    def test_conventional_with_scope_and_pr(self):
        c = rn.classify("fix(ui): reorder sidebar navigation (#74)", "")
        self.assertEqual((c["type"], c["scope"], c["desc"], c["pr"], c["breaking"]),
                         ("fix", "ui", "reorder sidebar navigation", 74, False))

    def test_last_pr_ref_wins(self):
        c = rn.classify("fix(ui): defer rollouts (#56) (#75)", "")
        self.assertEqual((c["pr"], c["desc"]), (75, "defer rollouts (#56)"))

    def test_breaking(self):
        self.assertTrue(rn.classify("feat(chart)!: rename ingress.host (#80)", "")["breaking"])
        self.assertTrue(rn.classify("feat: x (#81)", "BREAKING CHANGE: values renamed")["breaking"])

    def test_non_conventional(self):
        c = rn.classify("Update README", "")
        self.assertIsNone(c["type"])
        self.assertIsNone(c["pr"])


class UpgradeSection(unittest.TestCase):
    def test_extracts_until_next_heading(self):
        body = "Closes #1\n\n## Upgrade notes\n\nRename `ingress.host` to `ingress.hosts[0]`.\n\n## Verified\n\nstuff"
        self.assertEqual(rn.upgrade_section(body), "Rename `ingress.host` to `ingress.hosts[0]`.")

    def test_subheadings_stay_inside(self):
        body = "## Upgrade notes\nA\n### Details\nB\n## Verified\nC"
        self.assertEqual(rn.upgrade_section(body), "A\n### Details\nB")

    def test_agent_pr_footers_end_the_section(self):
        # Issue #88: real PR bodies follow the section with a Docs line and a footer.
        body = ("## Upgrade notes\n\nNone.\n\nDocs: this PR is the docs follow-up itself.\n\n"
                "🤖 Generated with [Claude Code](https://claude.com/claude-code)")
        self.assertEqual(rn.upgrade_section(body), "")
        body = ("## Upgrade notes\n\nNone. This only changes how future releases are described.\n\n"
                "Docs: `RELEASING.md` is updated here.\n")
        self.assertEqual(rn.upgrade_section(body), "")
        body = ("## Upgrade notes\n\n- **Copying changed.** Use Shift+drag.\n- Existing instances need a restart.\n\n"
                "Docs follow-up: https://example.com/issues/84\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)")
        self.assertEqual(rn.upgrade_section(body), "- **Copying changed.** Use Shift+drag.\n- Existing instances need a restart.")
        self.assertEqual(rn.upgrade_section("## Upgrade notes\nRename x.\n---\nfooter"), "Rename x.")

    def test_code_blocks_dont_end_the_section(self):
        # PR #207: a `# comment` in a ```sh block cut the section off mid-block,
        # and the unclosed fence swallowed the rest of the release notes.
        block = "```sh\n# Inside the agent container:\nmv a b\n---\n```"
        body = f"## Upgrade notes\n\nMigrate by hand:\n\n{block}\n\nThen restart.\n\n## Verified\nx"
        self.assertEqual(rn.upgrade_section(body), f"Migrate by hand:\n\n{block}\n\nThen restart.")
        body = "## Upgrade notes\n~~~~\n## not a heading\n```\n~~~~\nAfter.\n## Next"
        self.assertEqual(rn.upgrade_section(body), "~~~~\n## not a heading\n```\n~~~~\nAfter.")

    def test_heading_inside_code_block_is_not_the_section(self):
        body = "```md\n## Upgrade notes\nexample\n```\n\n## Upgrade notes\nReal."
        self.assertEqual(rn.upgrade_section(body), "Real.")

    def test_none_must_be_a_word(self):
        self.assertEqual(rn.upgrade_section("## Upgrade notes\nNonexistent keys are now rejected."),
                         "Nonexistent keys are now rejected.")

    def test_empty_none_and_placeholder(self):
        self.assertEqual(rn.upgrade_section("no section here"), "")
        self.assertEqual(rn.upgrade_section("## Upgrade notes\n\nNone.\n## Verified"), "")
        self.assertEqual(rn.upgrade_section("## Upgrade notes\n<!-- fill in -->\n"), "")
        self.assertEqual(rn.upgrade_section("### upgrade notes:\r\nN/A\r\n"), "")


class BuildInRepo(unittest.TestCase):
    """End to end against a throwaway git repo with app and agent-tools tags."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.old = os.getcwd()
        os.chdir(self.tmp.name)
        self.git("init", "-q", "-b", "main")
        self.git("config", "user.email", "t@example.com")
        self.git("config", "user.name", "t")
        self.write("charts/agenthive/values.yaml", "ingress:\n  host: a\n")
        self.write("agents/agent-tools/Dockerfile", "FROM scratch\n")
        self.write("agents/browser/Dockerfile", "FROM scratch\n")
        self.write("agents/browser-headless/Dockerfile", "FROM scratch\n")
        self.commit("chore: initial")
        self.git("tag", "v0.1.0")
        self.git("tag", "agent-tools-v0.1.0")
        self.write("agents/agent-tools/Dockerfile", "FROM alpine\n")
        self.commit("fix(tools): use alpine (#2)")
        self.git("tag", "agent-tools-v0.1.1")
        self.write("charts/agenthive/values.yaml", "ingress:\n  hosts: [a]\n")
        self.commit("feat(chart)!: support several hosts (#3)")
        self.write("x.txt", "1")
        self.commit("docs: explain hosts (#4)")
        self.git("tag", "v0.2.0-rc.1")
        self.write("y.txt", "1")
        self.commit("fix: last-minute fix (#5)")
        self.write("release-notes/v0.2.0.md", "Highlights: multi-host ingress.\n")
        self.commit("chore(release): v0.2.0 (#6)")
        self.git("tag", "v0.2.0")
        rn.pr_body = lambda repo, n: {3: "## Upgrade notes\nRename `ingress.host` to `ingress.hosts`.\n## Verified\nok"}.get(n, "")

    def tearDown(self):
        os.chdir(self.old)
        self.tmp.cleanup()

    def git(self, *a):
        subprocess.run(["git", *a], check=True, capture_output=True)

    def write(self, path, text):
        os.makedirs(os.path.dirname(path) or ".", exist_ok=True)
        with open(path, "w") as f:
            f.write(text)

    def commit(self, msg):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", msg)

    def test_previous_tags(self):
        self.assertIsNone(rn.previous_tag("v0.1.0"))
        self.assertEqual(rn.previous_tag("v0.2.0-rc.1"), "v0.1.0")
        self.assertEqual(rn.previous_tag("v0.2.0"), "v0.1.0")  # skips the rc
        self.assertEqual(rn.previous_tag("agent-tools-v0.1.1"), "agent-tools-v0.1.0")

    def test_app_release(self):
        notes = rn.build("v0.2.0", "o/r")
        self.assertTrue(notes.startswith("Highlights: multi-host ingress."))
        self.assertIn("## ⚠️ Upgrade notes", notes)
        self.assertIn("- **chart:** support several hosts (#3)", notes)  # breaking list
        self.assertIn("### support several hosts (#3)\n\nRename `ingress.host` to `ingress.hosts`.", notes)
        self.assertIn("## Chart values changes", notes)
        self.assertIn("+  hosts: [a]", notes)
        self.assertIn("### Documentation\n\n- explain hosts (#4)", notes)
        self.assertIn("### Fixes\n\n- last-minute fix (#5)", notes)
        self.assertNotIn("v0.2.0 (#6)", notes)  # release PR skipped
        self.assertIn("- **tools:** use alpine (#2)", notes)  # app notes list every commit in range
        self.assertTrue(notes.rstrip().endswith("compare/v0.1.0...v0.2.0"))

    def test_tools_release_only_lists_tools_commits(self):
        notes = rn.build("agent-tools-v0.1.1", "o/r")
        self.assertIn("- **tools:** use alpine (#2)", notes)
        self.assertNotIn("several hosts", notes)
        self.assertNotIn("Chart values changes", notes)

    def test_browser_release_only_lists_both_browser_images(self):
        self.git("tag", "browser-v0.1.0")
        self.write("agents/browser/Dockerfile", "FROM alpine\n")
        self.commit("feat(browser): add full image (#7)")
        self.write("agents/browser-headless/Dockerfile", "FROM alpine\n")
        self.commit("feat(browser): add headless image (#8)")
        self.write("agents/agent-tools/Dockerfile", "FROM busybox\n")
        self.commit("fix(tools): unrelated change (#9)")
        self.git("tag", "browser-v0.1.1")
        notes = rn.build("browser-v0.1.1", "o/r", fetch_pr_bodies=False)
        self.assertIn("add full image (#7)", notes)
        self.assertIn("add headless image (#8)", notes)
        self.assertNotIn("unrelated change", notes)

    def test_code_server_release_only_lists_code_server_image_commits(self):
        self.git("tag", "code-server-v0.1.0")
        self.write("agents/code-server/Dockerfile", "FROM alpine\n")
        self.commit("feat(code-server): add IDE image (#10)")
        self.write("agents/agent-tools/Dockerfile", "FROM busybox\n")
        self.commit("fix(tools): unrelated change (#11)")
        self.git("tag", "code-server-v0.1.1")
        notes = rn.build("code-server-v0.1.1", "o/r", fetch_pr_bodies=False)
        self.assertIn("add IDE image (#10)", notes)
        self.assertNotIn("unrelated change", notes)

    def test_first_release(self):
        self.assertEqual(rn.build("v0.1.0", "o/r"), "First release.\n")

    def test_tools_release_includes_readme_table(self):
        readme = (
            "# agent-tools\n\n"
            "## Images\n\n"
            "| Image | For | Commands |\n"
            "|---|---|---|\n"
            "| **Developer** | General | git, ssh |\n"
            "\n"
            "## Building\n\n"
            "stuff"
        )
        self.write("agents/agent-tools/README.md", readme)
        self.write("agents/agent-tools/Dockerfile", "FROM alpine3\n")
        self.commit("feat(tools): add README (#10)")
        self.git("tag", "agent-tools-v0.1.2")
        notes = rn.build("agent-tools-v0.1.2", "o/r", fetch_pr_bodies=False)
        self.assertIn("## Toolbox images", notes)
        self.assertIn("| **Developer** | General | git, ssh |", notes)
        self.assertNotIn("## Building", notes)  # only the Images table, not the rest

    def test_tools_release_no_table_without_readme(self):
        # agent-tools-v0.1.1 has no README.md, so no table section
        notes = rn.build("agent-tools-v0.1.1", "o/r", fetch_pr_bodies=False)
        self.assertNotIn("## Toolbox images", notes)


if __name__ == "__main__":
    unittest.main()
