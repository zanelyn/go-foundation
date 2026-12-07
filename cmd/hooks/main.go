// Command hooks installs the repository's optional staged-check Git hook.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	hookName           = "pre-commit"
	stagedCheckCommand = "task check:staged"
	hookScript         = "#!/bin/sh\nexec " + stagedCheckCommand + "\n"
)

func main() {
	logger := log.New(os.Stderr, "", 0)
	if len(os.Args) != 1 {
		logger.Fatal("usage: go -C engineering tool hooks")
	}
	if err := install(context.Background(), ""); err != nil {
		logger.Fatal(err)
	}
}

func install(ctx context.Context, dir string) (result error) {
	config := exec.CommandContext(ctx, "git", "config", "--get", "core.hooksPath")
	_, err := gitOutput(config, dir)
	if err == nil {
		return errors.New("core.hooksPath is configured; add `" + stagedCheckCommand + "` to your existing hook")
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); !ok || exitErr.ExitCode() != 1 {
		return fmt.Errorf("check core.hooksPath: %w", err)
	}

	findCommon := exec.CommandContext(ctx, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	out, err := gitOutput(findCommon, dir)
	if err != nil {
		return fmt.Errorf("locate the shared Git directory: %w", err)
	}
	// All linked worktrees use the common directory's hooks by default. Keep
	// "hooks" literal so the directory check can reject a symbolic link.
	common := strings.TrimSuffix(string(out), "\n")
	hooksDir := filepath.Join(common, "hooks")
	if err := ensureHooksDirectory(hooksDir); err != nil {
		return err
	}
	root, err := os.OpenRoot(hooksDir)
	if err != nil {
		return fmt.Errorf("open the hooks directory: %w", err)
	}
	defer func() { result = errors.Join(result, root.Close()) }()
	if _, err := root.Lstat(hookName); !errors.Is(err, fs.ErrNotExist) {
		return checkInstalledHook(root)
	}
	return writeHook(root)
}

func writeHook(root *os.Root) (result error) {
	// Publish only a complete hook, without replacing a concurrent installation.
	temp := ".go-hook-" + rand.Text()
	hook, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return fmt.Errorf("create temporary pre-commit hook: %w", err)
	}
	defer func() { result = errors.Join(result, root.Remove(temp)) }()
	_, writeErr := hook.WriteString(hookScript)
	if err := errors.Join(writeErr, hook.Chmod(0o700), hook.Close()); err != nil {
		return fmt.Errorf("write pre-commit hook: %w", err)
	}
	if err := root.Link(temp, hookName); errors.Is(err, fs.ErrExist) {
		return checkInstalledHook(root)
	} else if err != nil {
		return fmt.Errorf("install pre-commit hook: %w", err)
	}
	return nil
}

func gitOutput(cmd *exec.Cmd, dir string) ([]byte, error) {
	cmd.Dir = dir
	out, err := cmd.Output()
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && len(exitErr.Stderr) > 0 {
		return nil, fmt.Errorf("git: %w: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
	}
	return out, err
}

func ensureHooksDirectory(path string) error {
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("create hooks directory: %w", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect hooks directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%q is not a regular hooks directory; integrate the staged check manually", path)
	}
	return nil
}

func checkInstalledHook(root *os.Root) (result error) {
	conflict := fmt.Errorf("%q already exists; add `"+stagedCheckCommand+"` to your existing hook", filepath.Join(root.Name(), hookName))
	info, err := root.Lstat(hookName)
	if err != nil {
		return fmt.Errorf("inspect existing pre-commit hook: %w", err)
	}
	if !info.Mode().IsRegular() {
		return conflict
	}

	hook, err := root.Open(hookName)
	if err != nil {
		return fmt.Errorf("open existing pre-commit hook: %w", err)
	}
	defer func() { result = errors.Join(result, hook.Close()) }()
	opened, err := hook.Stat()
	if err != nil {
		return fmt.Errorf("inspect opened pre-commit hook: %w", err)
	}
	if !os.SameFile(info, opened) {
		return conflict
	}
	contents, err := io.ReadAll(io.LimitReader(hook, int64(len(hookScript)+1)))
	if err != nil {
		return fmt.Errorf("read existing pre-commit hook: %w", err)
	}
	if string(contents) != hookScript {
		return conflict
	}
	if opened.Mode().Perm()&0o100 == 0 {
		if err := hook.Chmod(opened.Mode().Perm() | 0o100); err != nil {
			return fmt.Errorf("make the pre-commit hook executable: %w", err)
		}
	}
	return nil
}
