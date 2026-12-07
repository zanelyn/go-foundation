package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestModuleDirectorySearchBoundary(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"repo/sub", "external/src"} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	put(t, "go.mod", "module example.org/parent\n")
	put(t, "external/go.mod", "module example.org/external\n")
	check := func(source, want string) {
		t.Helper()
		want, err := resolveWorktreePath(want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := moduleDirectory(source, "repo")
		if err != nil || got != want {
			t.Fatalf("moduleDirectory(%q) = %q, %v; want %q", source, got, err, want)
		}
	}
	check("repo/sub", "repo")
	check("external/src", "external")

	put(t, "repo/module.txt", "module example.org/nested\n")
	if err := os.Symlink(filepath.Join("..", "module.txt"), "repo/sub/go.mod"); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create a file symlink: %v", err)
		}
		t.Fatal(err)
	}
	check("repo/sub", "repo/sub")
	if err := os.Remove("repo/sub/go.mod"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", "go.mod"), "repo/sub/go.mod"); err != nil {
		t.Fatal(err)
	}
	if dir, err := moduleDirectory("repo/sub", "repo"); err == nil {
		t.Fatalf("accepted a manifest outside the checkout for %q", dir)
	}
}

func TestWorktreeFollowsPOSIXDirectorySymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX path traversal")
	}
	initRepo(t)
	for _, dir := range []string{"physical/child", "physical/.vscode"} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("physical/child", "alias"); err != nil {
		t.Fatal(err)
	}
	const decoy = "package decoy\n"
	put(t, "file.go", decoy)
	put(t, "physical/go.mod", "module example.org/physical\n")
	const dirtyPhysical = "package physical\n\nimport (\n\t\"example.org/physical/helper\"\n\t\"example.com/project/parent\"\n\t\"fmt\"\n)\n"
	put(t, "physical/file.go", dirtyPhysical)
	const selected = "alias/../file.go"
	if err := run(t.Context(), []string{"check", selected}); err == nil || !strings.Contains(err.Error(), "needs Go formatting") {
		t.Fatalf("check through symlink/..: %v", err)
	}
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var stdinFormatted bytes.Buffer
	if err := formatEditorBuffer(t.Context(), root, selected, strings.NewReader(dirtyPhysical), &stdinFormatted); err != nil {
		t.Fatalf("stdin through symlink/..: %v", err)
	}
	if err := run(t.Context(), []string{"write", selected}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, "physical/file.go"); !bytes.Equal(got, stdinFormatted.Bytes()) || string(read(t, "file.go")) != decoy {
		t.Fatalf("write and stdin disagreed through symlink/..:\nwrite:\n%s\nstdin:\n%s\ndecoy:\n%q", got, stdinFormatted.Bytes(), read(t, "file.go"))
	}
	put(t, "physical/.vscode/settings.json", "{} // settings\n")
	if err := os.Symlink("physical/.vscode", "editor"); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"check", "editor/settings.json"}); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	put(t, filepath.Join(external, "settings.json"), "{} // external settings\n")
	if err := os.Symlink(external, ".vscode"); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"check", ".vscode/settings.json"}); err == nil || !strings.Contains(err.Error(), "invalid JSON at") {
		t.Fatalf("expected strict JSON beyond the repository: %v", err)
	}
}

func TestWorktreeIndexSymlinkPlaceholder(t *testing.T) {
	initRepo(t)
	const path = "link.md"
	testGit(t, "config", "core.symlinks", "false")
	put(t, path, "target.md")
	oid := strings.TrimSpace(string(testGit(t, "hash-object", "-w", path)))
	testGit(t, "update-index", "--add", "--cacheinfo", "120000,"+oid+","+path)
	testGit(t, "checkout-index", "--force", "--", path)
	if err := run(t.Context(), []string{"check"}); err != nil {
		t.Fatalf("Git symlink placeholder: %v", err)
	}
	testGit(t, "config", "core.symlinks", "true")
	if err := run(t.Context(), []string{"check"}); err == nil || !strings.Contains(err.Error(), path+`": expected LF`) {
		t.Fatalf("expected the regular file replacing the symlink to be checked: %v", err)
	}
}

func TestWorktreeSkipsChildrenOfReplacedDirectory(t *testing.T) {
	for _, kind := range []string{"file", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			initRepo(t)
			if err := os.Mkdir("tracked", 0o700); err != nil {
				t.Fatal(err)
			}
			const child = "tracked/notes.md"
			put(t, child, "tracked\n")
			testGit(t, "add", "--", child)
			testGit(t, "update-index", "--assume-unchanged", "--", child)
			if err := os.Rename("tracked", "moved"); err != nil {
				t.Fatal(err)
			}
			put(t, ".gitignore", "/tracked\n")
			switch kind {
			case "file":
				put(t, "tracked", "ordinary file\n")
			case "symlink":
				outside := t.TempDir()
				put(t, filepath.Join(outside, "notes.md"), "external contents without a newline")
				if err := os.Symlink(outside, "tracked"); err != nil {
					if runtime.GOOS == "windows" {
						t.Skipf("cannot create a directory symlink: %v", err)
					}
					t.Fatal(err)
				}
			}
			if err := run(t.Context(), []string{"check"}); err != nil {
				t.Fatalf("bulk check opened a deleted Git path: %v", err)
			}
		})
	}
}

func TestWorktreeFromSubdirectoryWithRelativeGitPaths(t *testing.T) {
	initRepo(t)
	put(t, "notes.md", "missing newline")
	if err := os.Mkdir("sub", 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir("sub")
	t.Setenv("GIT_DIR", "../.git")
	t.Setenv("GIT_WORK_TREE", "..")
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")
	if err := run(t.Context(), []string{"check"}); err == nil || !strings.Contains(err.Error(), "notes.md") || !strings.Contains(err.Error(), "expected LF") {
		t.Fatalf("expected a working-tree error outside the caller's directory, got %v", err)
	}
}

func TestReplaceFormattedFileRejectsChangedSource(t *testing.T) {
	const dirty = "package p\nvar N=1\n"
	const saved = "package p\nvar N=2\n"
	const formatted = "package p\n\nvar N = 1\n"
	for _, tc := range []struct {
		name string
		want string
		save func(*testing.T, string)
	}{
		{"in-place edit", saved, func(t *testing.T, path string) {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			put(t, path, saved)
			// Preserve size and mtime so the check must compare contents.
			if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
		}},
		{"deletion", "", func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "source.go")
			put(t, path, dirty)
			source, mode, err := readWorktreeSource(path)
			if err != nil {
				t.Fatal(err)
			}
			tc.save(t, path)
			err = replaceFormattedFile(path, mode, source, []byte(formatted))
			if !errors.Is(err, errWorktreeSourceChanged) || !strings.Contains(err.Error(), "source.go") {
				t.Fatalf("expected a source conflict with its path, got %v", err)
			}
			if tc.want == "" {
				if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("expected source to stay deleted, got %v", err)
				}
			} else if got := string(read(t, path)); got != tc.want {
				t.Fatalf("source after failed write = %q, want %q", got, tc.want)
			}
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range files {
				if strings.HasPrefix(file.Name(), ".go-format-") {
					t.Errorf("left temporary file %s", file.Name())
				}
			}
		})
	}
}

func caseInsensitiveDirectory(t *testing.T) bool {
	t.Helper()
	put(t, "case-probe", "")
	if _, err := os.Stat("CASE-PROBE"); errors.Is(err, fs.ErrNotExist) {
		return false
	} else if err != nil {
		t.Fatal(err)
	}
	return true
}
