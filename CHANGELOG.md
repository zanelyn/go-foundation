# Changelog

All notable changes to `github.com/zanelyn/go-foundation` are documented in this file.

The format follows Semantic Versioning (`0.x` uses patch releases for compatible fixes and minor releases for new capabilities or breaking changes).

## [v0.1.4] - 2026-12-08

### Documentation

- Clarified documentation governance in the managed `docs/AGENTS.md`:
  - Included `CHANGELOG` in the English documentation list and refined Simplified Chinese scope to decisions and active iteration notes.
  - Replaced `Plans, Decisions, and Execution Records` with `Decisions and Release History`, clarifying ADR status lifecycle (`draft`, `approved`, `superseded`, `abandoned`), `CHANGELOG.md` release history, and retirement of temporary iteration records after release.
- Updated the cross-file decision-record anchor in the managed `docs/development/structure.md` (`#decisions-and-release-history`).
- Regenerated `engineering/foundation.lock`, updated README and architecture release examples to `v0.1.4`, and added this `CHANGELOG.md`.

### Upgrade

Run from the consumer Git root:

```sh
export GOFLAGS=" " GOWORK=off
go -C engineering get github.com/zanelyn/go-foundation@v0.1.4
go -C engineering tool foundation sync -root ..
task check:foundation
```

## [v0.1.3] - 2026-12-07

### Added

- Initial public release of `github.com/zanelyn/go-foundation` providing the `architecture` boundary checker, `cmd/format`, `cmd/foundation`, `cmd/hooks`, composite GitHub Action (`ci/`), and eleven embedded shared engineering assets.

[v0.1.4]: https://github.com/zanelyn/go-foundation/compare/v0.1.3...v0.1.4
[v0.1.3]: https://github.com/zanelyn/go-foundation/releases/tag/v0.1.3
