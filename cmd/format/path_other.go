//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

func resolveWorktreePath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		// Preserve symlink/.. until the filesystem has resolved the symlink.
		path = cwd + "/" + path
	}
	return filepath.EvalSymlinks(path)
}
