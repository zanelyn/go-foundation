package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

var errWorktreeSourceChanged = errors.New("source changed while formatting; rerun formatting")

func worktreePaths(ctx context.Context) ([]string, error) {
	paths, err := lsFiles(ctx, "--cached", "--others", "--exclude-standard", "--deduplicate")
	if err != nil {
		return nil, err
	}
	// A file or directory link can replace a tracked directory. Git still lists
	// its indexed children, but opening them could traverse outside the worktree.
	blockers, err := lsFiles(ctx, "--killed")
	if err != nil {
		return nil, err
	}
	if len(blockers) != 0 {
		blocked := make(map[string]bool, len(blockers))
		for _, name := range blockers {
			blocked[name] = true
		}
		paths = slices.DeleteFunc(paths, func(name string) bool {
			for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
				if blocked[dir] {
					return true
				}
			}
			return false
		})
	}
	symlinks, err := git(ctx, "config", "--type=bool", "--default=true", "--get", "core.symlinks")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(symlinks)) == "true" {
		return paths, nil
	}
	// With core.symlinks=false Git checks out a symlink as a regular file
	// containing the link target. Its index mode distinguishes it from source.
	index, err := lsFiles(ctx, "--stage")
	if err != nil {
		return nil, err
	}
	placeholders := make(map[string]bool)
	for _, record := range index {
		metadata, path, _ := strings.Cut(record, "\t")
		if strings.HasPrefix(metadata, "120000 ") && strings.HasSuffix(metadata, " 0") {
			placeholders[path] = true
		}
	}
	return slices.DeleteFunc(paths, func(path string) bool { return placeholders[path] }), nil
}

func (f formatter) worktree(ctx context.Context, paths []string, write bool) error {
	explicit := len(paths) > 0
	if !explicit {
		var err error
		paths, err = worktreePaths(ctx)
		if err != nil {
			return err
		}
	}
	root, err := resolveWorktreePath(f.root)
	if err != nil {
		return fmt.Errorf("resolve repository root: %w", err)
	}
	type worktreeFile struct{ path, checkPath string }
	var files []worktreeFile
	var needsGoFormatter bool
	for _, path := range paths {
		filename := path
		if !explicit {
			// Git supplies repository-relative names. A case-only rename may
			// leave the index spelling out of date on a case-insensitive disk.
			if !supportedWorktreeFile(strings.ToLower(path), write) {
				continue
			}
			filename = filepath.Join(f.root, path)
		}
		// #nosec G703 -- The CLI accepts explicit local paths and inspects each file type.
		info, err := os.Lstat(filename)
		if !explicit && errors.Is(err, fs.ErrNotExist) {
			continue // Tracked file deleted in the working tree.
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			if explicit {
				return fmt.Errorf("%q: expected a regular file", path)
			}
			continue
		}
		resolved, err := resolveWorktreePath(filename)
		if err != nil {
			return fmt.Errorf("resolve %q: %w", path, err)
		}
		checkPath := resolved
		if relative, err := filepath.Rel(root, resolved); err == nil && filepath.IsLocal(relative) {
			checkPath = relative
		} else if !explicit {
			continue
		}
		if !supportedWorktreeFile(checkPath, write) {
			if explicit {
				return fmt.Errorf("%q: unsupported file for this operation", path)
			}
			continue
		}
		needsGoFormatter = needsGoFormatter || filepath.Ext(checkPath) == ".go"
		files = append(files, worktreeFile{resolved, checkPath})
	}

	if needsGoFormatter {
		f, err = newFormatter(ctx, f.root, filepath.Join(f.root, formatterConfig))
		if err != nil {
			return err
		}
	}
	var problems []error
	goPaths := make(map[string][]string)
	for _, file := range files {
		tool := f
		isGo := filepath.Ext(file.checkPath) == ".go"
		if isGo {
			tool.root, err = moduleDirectory(filepath.Dir(file.path), root)
			if err != nil {
				problems = append(problems, err)
				continue
			}
		}
		if write {
			if err := tool.formatWorktreeFile(ctx, file.path); err != nil {
				problems = append(problems, err)
			}
			continue
		}
		if err := checkWorktreeFile(file.path, file.checkPath, isGo); err != nil {
			problems = append(problems, err)
			continue
		}
		if isGo {
			goPaths[tool.root] = append(goPaths[tool.root], file.path)
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(goPaths)) {
		f.root = dir
		if err := f.checkGoFiles(ctx, goPaths[dir]); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

// GCI resolves its localmodule section from the formatter process directory.
func moduleDirectory(sourceDir, fallback string) (_ string, result error) {
	dir, err := resolveWorktreePath(sourceDir)
	if err != nil {
		return "", err
	}
	repo, err := resolveWorktreePath(fallback)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(repo, dir)
	if err != nil || !filepath.IsLocal(rel) {
		// Explicit sources outside the checkout use their own module hierarchy.
		return nearestModule(dir, repo, os.Stat)
	}
	root, err := os.OpenRoot(repo)
	if err != nil {
		return "", err
	}
	defer func() { result = errors.Join(result, root.Close()) }()
	module, err := nearestModule(rel, ".", root.Stat)
	if err != nil {
		return "", err
	}
	return filepath.Join(repo, module), nil
}

func nearestModule(dir, fallback string, stat func(string) (fs.FileInfo, error)) (string, error) {
	for {
		info, err := stat(filepath.Join(dir, "go.mod"))
		if err == nil {
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("%s: expected a regular go.mod", dir)
			}
			return dir, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return fallback, nil
		}
		dir = parent
	}
}

func supportedWorktreeFile(path string, write bool) bool {
	if write {
		return filepath.Ext(path) == ".go"
	}
	return checkedFile(path)
}

func checkWorktreeFile(path, checkPath string, isGo bool) error {
	// #nosec G304 G703 -- The CLI reads regular source files selected by Git or the caller.
	src, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %q: %w", path, err)
	}
	if err := checkTextContents(checkPath, src); err != nil {
		return fmt.Errorf("%q: %w", path, err)
	}
	if isGo {
		if err := checkGoSyntax(path, src); err != nil {
			return fmt.Errorf("%q: %w", path, err)
		}
	}
	return nil
}

func (f formatter) formatWorktreeFile(ctx context.Context, path string) error {
	src, mode, err := readWorktreeSource(path)
	if err != nil {
		return fmt.Errorf("read %q: %w", path, err)
	}
	formatted, err := f.formatSource(ctx, path, src)
	if err != nil {
		return fmt.Errorf("format %q: %w", path, err)
	}
	if bytes.Equal(src, formatted) {
		return nil
	}
	return replaceFormattedFile(path, mode, src, formatted)
}

func readWorktreeSource(path string) ([]byte, fs.FileMode, error) {
	// #nosec G703 -- The formatter inspects the resolved source path before reading it.
	info, err := os.Lstat(path)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, errWorktreeSourceChanged
	}
	// #nosec G304 G703 -- The CLI reads the selected regular Go source file.
	source, err := os.ReadFile(path)
	return source, info.Mode(), err
}

func replaceFormattedFile(path string, mode fs.FileMode, source, formatted []byte) (result error) {
	// Write the complete result next to the original before replacing it.
	file, err := os.CreateTemp(filepath.Dir(path), ".go-format-*")
	if err != nil {
		return err
	}
	defer func() {
		// #nosec G703 -- The removal targets only the newly created temporary file.
		if err := os.Remove(file.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}()
	_, writeErr := file.Write(formatted)
	modeErr := file.Chmod(mode.Perm())
	if err := errors.Join(writeErr, modeErr, file.Close()); err != nil {
		return err
	}
	// Verify the source after preparing the replacement to keep the check-to-rename window short.
	current, currentMode, err := readWorktreeSource(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = errWorktreeSourceChanged
	}
	if err != nil {
		return fmt.Errorf("verify source %q: %w", path, err)
	}
	if currentMode != mode || !bytes.Equal(current, source) {
		return fmt.Errorf("verify source %q: %w", path, errWorktreeSourceChanged)
	}
	// #nosec G703 -- The destination is the validated Go source selected for formatting.
	return os.Rename(file.Name(), path)
}
