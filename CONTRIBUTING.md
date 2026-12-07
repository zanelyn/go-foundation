# Contributing to Go Foundation

Thank you for your interest in contributing to Go Foundation.

## Before You Start

- Read the [engineering rules](AGENTS.md), [package boundaries](docs/development/structure.md), and [Git and release conventions](docs/development/git.md#commit-boundaries-and-messages).
- Install the Go toolchain version in [`go.mod`](go.mod), Git, Task 3.55.0, and the pinned `golangci-lint` version reported by `go -C engineering tool format version`.
- Keep changes focused on one clear purpose with matching tests and documentation. When updating `README.md`, keep `README.zh-CN.md` aligned in the same change.

## Verification

Run the local quality gate from the repository root before opening a pull request:

```sh
export GOFLAGS=" " GOWORK=off
task check
task test:race
task check:staged
```

For changes affecting embedded assets, module packaging, or CLI distribution, also run the external-consumer acceptance check (requires Python 3.9 or later; use `py -3` on Windows):

```sh
python3 acceptance/consumer.py
```

## Pull Requests and Commits

- Follow the commit message conventions in [docs/development/git.md](docs/development/git.md#commit-boundaries-and-messages).
- Never include secrets, private repository references, or local machine paths.
- Report security issues privately through [SECURITY.md](SECURITY.md) rather than opening a public issue or pull request.
