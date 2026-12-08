# Go Foundation

English | [简体中文](README.zh-CN.md)

[![CI](https://github.com/zanelyn/go-foundation/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/zanelyn/go-foundation/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/zanelyn/go-foundation/architecture.svg)](https://pkg.go.dev/github.com/zanelyn/go-foundation/architecture)
[![Go Version](https://img.shields.io/github/go-mod/go-version/zanelyn/go-foundation)](go.mod)
[![Version](https://img.shields.io/github/v/tag/zanelyn/go-foundation?sort=semver&label=version)](https://github.com/zanelyn/go-foundation/tags)
[![License](https://img.shields.io/badge/License-Apache--2.0-blue)](LICENSE)

[Adopt](#adopt-the-foundation) · [Upgrade](#upgrade) · [Policy Example](engineering/architecture/policy.go) · [Feedback](#feedback-and-security)

Go Foundation provides the shared tools and engineering conventions used across zanelyn's Go repositories. Adopting it installs the eleven embedded configuration, collaboration rule, and VS Code workspace files while keeping each project's `Taskfile.yaml`, architecture policy, and release workflow under project control.

## What It Provides

| Component | Import or path | Purpose |
| --- | --- | --- |
| Architecture checker | [`github.com/zanelyn/go-foundation/architecture`](https://pkg.go.dev/github.com/zanelyn/go-foundation/architecture) | Enforces module registration, import boundaries, compiled dependency closures, and exported Go type origins across target platforms. |
| Formatter CLI | `github.com/zanelyn/go-foundation/cmd/format` | Formats Go files and editor buffers. Checks Go formatting, JSON/JSONC syntax, YAML conflict markers, and text conventions in the worktree and Git index. |
| Asset sync CLI | `github.com/zanelyn/go-foundation/cmd/foundation` | Initializes, verifies, and updates the eleven embedded configuration and rule files against `engineering/foundation.lock`. |
| Hook installer | `github.com/zanelyn/go-foundation/cmd/hooks` | Installs an optional `pre-commit` hook that checks staged changes without modifying the index or worktree. |
| Composite Action | `zanelyn/go-foundation/ci@<commit-sha>` | Installs Task 3.55.0 along with the Go and `golangci-lint` versions required by the checkout. |

## Adopt the Foundation

Prerequisites: Go 1.27.4 or later, Git, [Task 3.55.0](https://github.com/go-task/task/releases/tag/v3.55.0), and [golangci-lint 2.15.0](https://github.com/golangci/golangci-lint/releases/tag/v2.15.0).

Run the commands below from the project's Git root and replace `example.org/project` with its module path:

```sh
export GOFLAGS=" " GOWORK=off
mkdir -p engineering
go -C engineering mod init example.org/project/engineering
go -C engineering get -tool \
  github.com/zanelyn/go-foundation/cmd/format@v0.1.4 \
  github.com/zanelyn/go-foundation/cmd/foundation@v0.1.4 \
  github.com/zanelyn/go-foundation/cmd/hooks@v0.1.4
go -C engineering tool foundation init -root ..
go -C engineering tool foundation check -root ..
```

`init` creates missing files and adopts existing regular files with matching bytes. It reports conflicting paths before writing. Review the resulting files, including `engineering/go.mod`, `engineering/go.sum`, and `engineering/foundation.lock`.

Include the shared tasks in the root `Taskfile.yaml`:

```yaml
version: "3"

includes:
  foundation:
    taskfile: ./engineering/tasks.yaml
    flatten: true
```

Run the shared checks:

```sh
task fmt:check
task check:foundation
```

After staging the adoption files, run `task check:staged`. Optionally install the pre-commit hook with `task hooks:install`, or add `task check:staged` to your existing hook.

Define the project's modules, packages, allowed imports, and build targets in `engineering/architecture/policy.go`, document project ownership in `docs/architecture.md` (both linked from the adopted `AGENTS.md`), and invoke `architecture.Check` from your engineering command. See the [single-module policy example](engineering/architecture/policy.go) and the [two-module consumer probe](acceptance/testdata/probe/main.go).

In GitHub Actions, pin `zanelyn/go-foundation/ci@<commit-sha>` to the full commit SHA of the chosen release tag. Set `directory` when the checkout is below the workflow workspace.

## Upgrade

Set `version` to the target release and run from the project's Git root:

```sh
export GOFLAGS=" " GOWORK=off
version=v0.1.4
go -C engineering get "github.com/zanelyn/go-foundation@${version}"
go -C engineering tool foundation sync -root ..
task check:foundation
task fmt:check
```

`sync` compares each managed file against its previous SHA-256 in `engineering/foundation.lock` and the target embedded bytes. If a local edit conflicts, save local changes separately, restore the file from the old release (or replace it with the target release file), and rerun `sync` with the same version. Keep the module update, managed file changes, and lock update together.

## Documentation and Development

- [Architecture and release verification](docs/architecture.md)
- [Engineering rules](AGENTS.md)
- [Go package and file boundaries](docs/development/structure.md)
- [Formatting and verification](docs/development/verification.md)
- [Git and releases](docs/development/git.md)
- [Contributing guide](CONTRIBUTING.md)
- [Changelog](CHANGELOG.md)

See [CONTRIBUTING.md](CONTRIBUTING.md) for local verification commands and pull request conventions.

## Feedback and Security

- Report a bug: [Open a bug report](https://github.com/zanelyn/go-foundation/issues/new?template=bug_report.yml)
- Request a feature: [Open a feature request](https://github.com/zanelyn/go-foundation/issues/new?template=feature_request.yml)
- Report a security vulnerability: **Do not open a public issue.** Follow the [Security Policy](SECURITY.md) to submit a private report via [GitHub Security Advisories](https://github.com/zanelyn/go-foundation/security/advisories/new).

## License

Copyright 2026 zanelyn

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE).
