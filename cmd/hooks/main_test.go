package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInstallRestoresExecutableHook(t *testing.T) {
	dir := initRepo(t)
	path := filepath.Join(dir, ".git", "hooks", "pre-commit")
	if err := install(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	const want = "#!/bin/sh\nexec task check:staged\n"
	if got := readHook(t, path); got != want {
		t.Fatalf("hook contents = %q, want %q", got, want)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := install(t.Context(), dir); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o100 == 0 {
			t.Fatal("hook needs owner execute permission")
		}
	}
}

func TestInstallRefusesExistingHook(t *testing.T) {
	dir := initRepo(t)
	hooksDir := filepath.Join(dir, ".git", "hooks")
	if err := os.Mkdir(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(hooksDir, "pre-commit")
	const existing = "#!/bin/sh\nexit 0\n"
	if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := install(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("install error = %v, want existing hook conflict", err)
	}
	if got := readHook(t, path); got != existing {
		t.Fatalf("existing hook contents = %q, want %q", got, existing)
	}
}

func TestInstallFromLinkedWorktree(t *testing.T) {
	dir := initRepo(t)
	add := exec.CommandContext(t.Context(), "git", "worktree", "add", "--orphan", "linked")
	if _, err := gitOutput(add, dir); err != nil {
		t.Fatal(err)
	}
	if err := install(t.Context(), filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	if got := readHook(t, filepath.Join(dir, ".git", "hooks", hookName)); got != hookScript {
		t.Fatalf("shared pre-commit hook = %q, want %q", got, hookScript)
	}
}

func TestInstallRefusesConfiguredHooksPath(t *testing.T) {
	dir := initRepo(t)
	config := exec.CommandContext(t.Context(), "git", "config", "core.hooksPath", "custom-hooks")
	if _, err := gitOutput(config, dir); err != nil {
		t.Fatal(err)
	}
	if err := install(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "core.hooksPath") {
		t.Fatalf("install error = %v, want configured path conflict", err)
	}
	for _, path := range []string{"custom-hooks", ".git/hooks"} {
		if _, err := os.Stat(filepath.Join(dir, path)); !os.IsNotExist(err) {
			t.Fatalf("install unexpectedly changed %q: %v", path, err)
		}
	}
}

func TestInstallRefusesSymlinkHook(t *testing.T) {
	dir := initRepo(t)
	hooksDir := filepath.Join(dir, ".git", "hooks")
	if err := os.Mkdir(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "outside-hook")
	if err := os.WriteFile(target, []byte(hookScript), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(hooksDir, "pre-commit")
	makeSymlink(t, target, path)
	if err := install(t.Context(), dir); err == nil {
		t.Fatalf("install error = %v, want symlink hook conflict", err)
	}
	if linkedPath, err := os.Readlink(path); err != nil || linkedPath != target {
		t.Fatalf("symlink target = %q, error = %v, want %q", linkedPath, err, target)
	}
}

func TestInstallRefusesSymlinkHooksDirectory(t *testing.T) {
	dir := initRepo(t)
	target := t.TempDir()
	makeSymlink(t, target, filepath.Join(dir, ".git", "hooks"))
	if err := install(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "integrate the staged check manually") {
		t.Fatalf("install error = %v, want symlink directory conflict", err)
	}
	if _, err := os.Stat(filepath.Join(target, "pre-commit")); !os.IsNotExist(err) {
		t.Fatalf("install unexpectedly changed symlink target: %v", err)
	}
}

func makeSymlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create a symlink on this Windows host: %v", err)
		}
		t.Fatal(err)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("Git unavailable: %v", err)
	}
	dir := t.TempDir()
	// Do not let a caller's hook environment or config redirect fixture writes.
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "unused-gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	init := exec.CommandContext(t.Context(), "git", "init", "--template=")
	if _, err := gitOutput(init, dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func readHook(t *testing.T, path string) string {
	t.Helper()
	// #nosec G304 -- Tests read hook files from disposable repositories.
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(contents)
}
