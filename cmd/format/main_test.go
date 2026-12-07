package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initRepo(t *testing.T) {
	t.Helper()
	config := read(t, filepath.Join("..", "..", ".golangci.yml"))
	isolateGit(t)
	t.Chdir(t.TempDir())
	testGit(t, "init", "--quiet", "--template=")
	testGit(t, "config", "core.autocrlf", "false")
	testGit(t, "config", "core.hooksPath", "unused-hooks")
	put(t, formatterConfig, string(config))
	put(t, "go.mod", "module example.com/project\n")
	testGit(t, "add", "--", formatterConfig, "go.mod")
}

func isolateGit(t *testing.T) {
	t.Helper()
	// A caller may itself be running in a Git hook with an alternate index.
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_ATTR_NOSYSTEM", "1")
}

func testGit(t *testing.T, args ...string) []byte {
	t.Helper()
	// #nosec G204 -- Test callers supply Git commands for isolated fixtures.
	out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return out
}

func put(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	// #nosec G304 -- Test callers supply fixture paths.
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestInvalidCommandReturnsUsageWithoutGit(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	for _, args := range [][]string{
		nil,
		{"unknown"},
		{"version", "extra"},
		{"staged", "extra"},
		{"stdin", "first", "second"},
		{"write"},
	} {
		if err := run(t.Context(), args); err == nil || err.Error() != usage {
			t.Errorf("args %q: want usage, got %v", args, err)
		}
	}
}

func TestWorktreeLoadsFormatterOnlyForGoFiles(t *testing.T) {
	initRepo(t)
	if err := os.Remove(formatterConfig); err != nil {
		t.Fatal(err)
	}
	put(t, "notes.md", "valid text\n")
	if err := run(t.Context(), []string{"check"}); err != nil {
		t.Fatalf("text-only repository check: %v", err)
	}
	put(t, "source.go", "package example\n")
	if err := run(t.Context(), []string{"check", "notes.md"}); err != nil {
		t.Fatalf("scoped text-only check: %v", err)
	}
	if err := run(t.Context(), []string{"check"}); err == nil || !strings.Contains(err.Error(), "locate formatter configuration") {
		t.Fatalf("Go check should require the formatter configuration: %v", err)
	}
}

func TestWorktreeScope(t *testing.T) {
	initRepo(t)
	const dirty = "package p\nvar X=2\n"
	put(t, ".gitignore", "ignored.go\n")
	put(t, "-target.go", dirty)
	put(t, "ignored.go", dirty)
	put(t, "deleted.go", dirty)
	testGit(t, "add", "deleted.go")
	if err := os.Remove("deleted.go"); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"check"}); err == nil || !strings.Contains(err.Error(), "-target.go") {
		t.Fatalf("expected an unformatted untracked path, got %v", err)
	}
	if err := run(t.Context(), []string{"write", "-target.go"}); err != nil {
		t.Fatal(err)
	}
	if string(read(t, "ignored.go")) != dirty {
		t.Fatal("write changed an unrelated file")
	}
	if err := run(t.Context(), []string{"check"}); err != nil {
		t.Fatal(err)
	}
}

func TestTextRejectsNULInWorktreeAndIndex(t *testing.T) {
	initRepo(t)
	const path = "notes.md"
	put(t, path, "hard break  \nnext\x00 line\n")
	if err := run(t.Context(), []string{"check"}); err == nil || !strings.Contains(err.Error(), path+`": unexpected NUL byte`) {
		t.Fatalf("working-tree check did not reject NUL: %v", err)
	}
	testGit(t, "add", "--", path)
	put(t, path, "hard break  \nnext line\n")
	if err := run(t.Context(), []string{"check"}); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"staged"}); err == nil || !strings.Contains(err.Error(), `staged "notes.md": unexpected NUL byte`) {
		t.Fatalf("staged check did not reject NUL: %v", err)
	}
	testGit(t, "add", "--", path)
	if err := run(t.Context(), []string{"staged"}); err != nil {
		t.Fatal(err)
	}
}

func TestGoFormattingNormalizesImportGroups(t *testing.T) {
	initRepo(t)
	const dirty = `package p

import (
	"example.com/project"
	"example.com/project/sub"

	"net/http"

	"example.com/project-extra"
	"fmt"
)
`
	const want = `package p

import (
	"fmt"
	"net/http"

	"example.com/project-extra"

	"example.com/project"
	"example.com/project/sub"
)
`
	const name = "-grouped file.go"
	path, err := filepath.Abs(name)
	if err != nil {
		t.Fatal(err)
	}
	put(t, path, dirty)
	testGit(t, "add", "--", name)
	if err := run(t.Context(), []string{"check", path}); err == nil || !strings.Contains(err.Error(), "needs Go formatting") {
		t.Fatalf("worktree did not reject malformed import grouping: %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"write", path}); err != nil {
		t.Fatal(err)
	}
	if got := string(read(t, path)); got != want {
		t.Fatalf("got formatted source:\n%s\nwant:\n%s", got, want)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode().Perm() != after.Mode().Perm() {
		t.Fatalf("source permissions changed from %s to %s", before.Mode(), after.Mode())
	}
	if err := run(t.Context(), []string{"staged"}); err == nil || !strings.Contains(err.Error(), name) {
		t.Fatalf("staged check did not reject malformed import grouping: %v", err)
	}
	testGit(t, "add", "--", name)
	put(t, "go.mod", "module example.com/project-extra\n")
	if err := run(t.Context(), []string{"staged"}); err != nil {
		t.Fatalf("an unstaged module rename changed the indexed import groups: %v", err)
	}
}

func TestWorktreeChecksGoFilesInBatch(t *testing.T) {
	initRepo(t)
	const dirty = "package p\nvar X=2\n"
	const generated = "// Code generated by the fixture. DO NOT EDIT.\n\n" + dirty
	const invalid = "broken.go"
	const generatedName = "generated.go"
	paths := []string{"-ordinary file.go", "_unscheduled.go"}
	for _, path := range paths {
		put(t, path, dirty)
	}
	put(t, invalid, "package p\nfunc broken\n")
	put(t, generatedName, generated)

	err := run(t.Context(), []string{"check"})
	if err == nil {
		t.Fatal("working-tree check accepted invalid and unformatted files")
	}
	for _, path := range paths {
		if !strings.Contains(err.Error(), path) {
			t.Errorf("missing formatting diagnostic for %s: %v", path, err)
		}
		if string(read(t, path)) != dirty {
			t.Errorf("working-tree check changed %s", path)
		}
	}
	if !strings.Contains(err.Error(), invalid) || !strings.Contains(err.Error(), "expected '('") {
		t.Errorf("missing syntax diagnostic for %s: %v", invalid, err)
	}
	if strings.Contains(err.Error(), generatedName) {
		t.Errorf("working-tree check rejected generated source: %v", err)
	}

	if err := run(t.Context(), append([]string{"write", generatedName}, paths...)); err != nil {
		t.Fatal(err)
	}
	if string(read(t, generatedName)) != generated {
		t.Fatal("write changed generated source")
	}
	if err := run(t.Context(), append([]string{"check", generatedName}, paths...)); err != nil {
		t.Fatalf("working-tree check disagrees with formatted output: %v", err)
	}
}

func TestGitFailuresBlockChecks(t *testing.T) {
	isolateGit(t)
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	t.Chdir(dir)
	for _, mode := range []string{"staged", "check"} {
		if _, ok := errors.AsType[*exec.ExitError](run(t.Context(), []string{mode})); !ok {
			t.Errorf("%s outside a repository did not fail via git", mode)
		}
	}
}

func TestFormattingUsesEachSourceModule(t *testing.T) {
	initRepo(t)
	const folder = "nested/pkg"
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	put(t, "nested/go.mod", "module example.org/inner\n")
	const src = `package p

import (
	"example.org/inner/helper"
	"example.com/project/parent"
	"fmt"
)
`
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	outputFor := func(dir string) []byte {
		t.Helper()
		// #nosec G204 -- This oracle uses the fixture repository configuration.
		cmd := exec.CommandContext(t.Context(), "golangci-lint", "fmt", "--config", filepath.Join(root, formatterConfig), "--stdin")
		cmd.Dir, cmd.Stdin = dir, strings.NewReader(src)
		want, err := output(cmd)
		if err != nil {
			t.Fatal(err)
		}
		return want
	}
	rootWant, nestedWant := outputFor("."), outputFor("nested")
	if bytes.Equal(rootWant, nestedWant) {
		t.Fatal("fixture must distinguish the two module import groups")
	}
	const nested = folder + "/source.go"
	put(t, "outer.go", src)
	put(t, nested, src)
	if err := run(t.Context(), []string{"write", "outer.go", nested}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(read(t, nested), nestedWant) || !bytes.Equal(read(t, "outer.go"), rootWant) {
		t.Fatal("worktree writes differ from per-module golangci-lint")
	}
	if err := run(t.Context(), []string{"check"}); err != nil {
		t.Fatal(err)
	}
	// Stage a module boundary with no working copy, and add a closer
	// untracked one. Only the first may influence indexed import grouping.
	testGit(t, "add", "--", "outer.go", nested, "nested/go.mod")
	if err := os.Remove("nested/go.mod"); err != nil {
		t.Fatal(err)
	}
	put(t, folder+"/go.mod", "module example.com/project\n")
	if err := run(t.Context(), []string{"staged"}); err != nil {
		t.Fatalf("staged module boundary: %v", err)
	}
	put(t, nested, string(rootWant))
	testGit(t, "add", "--", nested)
	if err := run(t.Context(), []string{"staged"}); err == nil || !strings.Contains(err.Error(), nested) {
		t.Fatalf("root grouping in nested indexed file: %v", err)
	}
	put(t, "nested/go.mod", "module example.org/inner\n")
	if err := os.Remove(folder + "/go.mod"); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{nested, folder} {
		t.Run(source, func(t *testing.T) {
			var got bytes.Buffer
			if err := formatEditorBuffer(t.Context(), root, source, strings.NewReader(src), &got); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), nestedWant) {
				t.Fatalf("editor formatting differs from per-module golangci-lint:\n%s", got.Bytes())
			}
		})
	}
}
