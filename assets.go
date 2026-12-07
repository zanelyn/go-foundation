// Package foundation distributes the shared engineering assets of this module version.
package foundation

import (
	"embed"
	"io/fs"
)

//go:embed .editorconfig
//go:embed .gitattributes
//go:embed .golangci.yml
//go:embed .vscode/extensions.json
//go:embed .vscode/settings.json
//go:embed AGENTS.md
//go:embed docs/AGENTS.md
//go:embed docs/development/git.md
//go:embed docs/development/structure.md
//go:embed docs/development/verification.md
//go:embed engineering/tasks.yaml
var assets embed.FS

// Assets returns the read-only shared files, addressed relative to the consumer root.
func Assets() fs.FS { return assets }
