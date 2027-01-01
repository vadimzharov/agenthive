# Contributing to AgentHive

AgentHive runs coding agents (Claude Code, Codex CLI, opencode) on your
own Kubernetes cluster, each in its own sandbox, from one web UI.

## Reporting bugs and requesting features

Open an issue on GitHub:

- **Bug reports**: use the "Bug report" template. Include the AgentHive
  version, what happened, what you expected, and steps to reproduce.
- **Feature requests**: use the "Feature request" template. Describe the
  problem, your proposed solution, and any alternatives you've considered.

Do not open issues for security vulnerabilities. See
[SECURITY.md](SECURITY.md) for the private reporting process.

## Pull requests

Pull requests are accepted **by invitation only**. Outside PRs may be closed
without review. The maintainer triages new issues; AI agents working in this
repo will not act on an outside issue until the maintainer has labelled it.

If you're invited to contribute:

1. Read [`AGENTS.md`](AGENTS.md) -- it covers branching, PR format, build
   commands, and verification.
2. Follow **Conventional Commits** for PR titles (e.g. `fix(ui): …`,
   `feat(api): …`). PRs are squash-merged, so the title becomes the
   release-notes line.
3. Build and test before pushing. The `AGENTS.md` "Build and check"
   section has the commands (`go build`, `go vet`, `gofmt`, `go test`,
   the web build and tests, `helm lint`). The `checks.yml` workflow runs these
   automatically on PRs.
4. Open a draft PR, say in it how you tested the change, and ask for
   review. The maintainer runs the live verification on a test cluster.

## AI agents

AI agents work in this repo on behalf of the maintainer. See
[`AGENTS.md`](AGENTS.md) for how they operate, what they're allowed to do,
and how to interact with their work through GitHub issues and PRs.

## License

Contributions are licensed under the Apache License 2.0. By submitting a
contribution, you agree that it will be licensed under the terms of the
[Apache License 2.0](LICENSE) (see Section 5 of the license for the
contributor grant).
