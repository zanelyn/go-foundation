# Go Foundation architecture

Go Foundation releases one module at `github.com/zanelyn/go-foundation`. Consumers register the commands in their engineering module. This checkout registers them in the root module, so `go -C engineering tool` works with the same shared tasks in both layouts.

## Packages and ownership

| Path | Responsibility |
| --- | --- |
| Root package | Embed the eleven shared files by name and expose a read-only filesystem. |
| `architecture` | Validate module identity, package ownership, source imports, compiled dependencies, and exported type origins. Uses the standard library. |
| `cmd/foundation` | Install, compare, and synchronize shared files against their embedded bytes. |
| `cmd/format` | Check worktree or index bytes, format Go buffers, and write selected Go files. |
| `cmd/hooks` | Install the optional pre-commit check in the common Git directory. |
| `engineering/architecture` | Apply this repository's package and dependency policy. |

The [package policy](../engineering/architecture/policy.go) checks `linux/amd64`, `windows/amd64`, and `darwin/amd64` with CGO disabled. Native tests cover host-specific filesystem and Git behavior.

## Shared assets

The eleven shared files are declared individually in [assets.go](../assets.go). `engineering/foundation.lock` records the installed bytes, and the selected tool supplies the target contents. See [Shared files](development/verification.md#shared-files) for consumer adoption, sync, and conflict recovery.

After editing embedded files in this repository, regenerate and review the lock diff:

```sh
(
  scratch=$(mktemp -d)
  trap 'rm -rf "$scratch"' EXIT
  GOFLAGS=" " GOWORK=off go -C engineering tool foundation init -root "$scratch"
  cp "$scratch/engineering/foundation.lock" engineering/foundation.lock
)
task check:foundation
```

## Releases

Verify each release candidate from the repository root (set `version` to the target tag):

```sh
export GOFLAGS=" " GOWORK=off
version=v0.1.3
task check
task test:race
python3 acceptance/consumer.py --version "$version"
```

The acceptance script packages the checkout as a versioned Go module, resolves it from a local module proxy into an empty module cache, and tests an external consumer without a local replace. Record the reported ZIP SHA-256 and Go module checksum with the candidate revision. Verify that the Ubuntu, Windows, and macOS CI jobs pass on the release revision. Publication uses an annotated tag after release approval. [Git and releases](development/git.md)
