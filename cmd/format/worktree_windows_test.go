package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWorktreeJSONViaShortFilename(t *testing.T) {
	initRepo(t)
	const filename = "application-settings.json"
	put(t, filename, "{} // requires strict JSON\n")
	name, err := windows.UTF16PtrFromString(filename)
	if err != nil {
		t.Fatal(err)
	}
	var short [windows.MAX_PATH]uint16
	n, err := windows.GetShortPathName(name, &short[0], uint32(len(short)))
	if err != nil || n >= uint32(len(short)) {
		t.Fatalf("get short filename: length %d, error %v", n, err)
	}
	alias := windows.UTF16ToString(short[:n])
	if strings.EqualFold(filepath.Ext(alias), ".json") {
		t.Skip("this volume does not assign 8.3 filenames")
	}
	if err := run(t.Context(), []string{"check", alias}); err == nil || !strings.Contains(err.Error(), "invalid JSON at") {
		t.Fatalf("expected strict JSON through %s, got %v", alias, err)
	}
}

func TestWorktreeWritesDriveRelativeSource(t *testing.T) {
	initRepo(t)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	volume := filepath.VolumeName(dir)
	if !strings.HasSuffix(volume, ":") {
		t.Skip("fixture is on a network share")
	}
	const file = "sample.go"
	put(t, file, "package p\nvar X=1\n")
	if err := run(t.Context(), []string{"write", volume + file}); err != nil {
		t.Fatal(err)
	}
	if got := string(read(t, file)); got != "package p\n\nvar X = 1\n" {
		t.Fatalf("formatted drive-relative source = %q", got)
	}
}

func TestWorktreeJSONThroughJunctions(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, parent := range []string{"repo", "outside"} {
		if err := os.MkdirAll(filepath.Join(parent, ".vscode"), 0o700); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(parent, ".vscode", "settings.json"), "{} // VS Code settings\n")
	}
	for _, junction := range []struct{ link, target string }{{"alias", "repo"}, {`repo\linked`, "outside"}} {
		// #nosec G204 -- Both junction arguments are fixed names inside the temporary directory.
		cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", junction.link, junction.target)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("create junction %s: %v: %s", junction.link, err, out)
		}
	}
	paths := []string{`alias\.vscode\settings.json`, `repo\.vscode\settings.json`}
	if caseInsensitiveDirectory(t) {
		paths = append(paths, `alias\.VSCODE\SETTINGS.JSON`)
	}
	for _, root := range []string{"repo", "alias"} {
		f := formatter{root: filepath.Join(dir, root)}
		for _, path := range paths {
			if err := f.worktree(t.Context(), []string{filepath.Join(dir, path)}, false); err != nil {
				t.Errorf("check %s with root %s: %v", path, root, err)
			}
		}
		path := filepath.Join(root, "linked", ".vscode", "settings.json")
		if err := f.worktree(t.Context(), []string{path}, false); err == nil || !strings.Contains(err.Error(), "invalid JSON at") {
			t.Errorf("check %s: expected strict JSON beyond the junction, got %v", path, err)
		}
	}
}

func TestWorktreeRecognizesOnDiskTextAndGoCasing(t *testing.T) {
	initRepo(t)
	requireCaseInsensitiveDirectory(t)
	put(t, "README.md", "no final newline")
	if err := run(t.Context(), []string{"check", "README.MD"}); err == nil || !strings.Contains(err.Error(), "expected LF") {
		t.Fatalf("expected a Markdown content error through uppercase alias: %v", err)
	}
	put(t, "sample.go", "package p\nvar X=1\n")
	if err := run(t.Context(), []string{"write", "SAMPLE.GO"}); err != nil {
		t.Fatal(err)
	}
	resolved, err := resolveWorktreePath("sample.go")
	if err != nil || filepath.Base(resolved) != "sample.go" || string(read(t, "sample.go")) != "package p\n\nvar X = 1\n" {
		t.Fatalf("expected formatted sample.go with original casing: %q, %v", resolved, err)
	}
}

func requireCaseInsensitiveDirectory(t *testing.T) {
	t.Helper()
	if !caseInsensitiveDirectory(t) {
		t.Skip("fixture filesystem is case-sensitive")
	}
}

func TestWorktreeJSONUsesDiskCaseAfterRename(t *testing.T) {
	initRepo(t)
	requireCaseInsensitiveDirectory(t)
	if err := os.Mkdir(".vscode", 0o700); err != nil {
		t.Fatal(err)
	}
	const indexed = ".vscode/settings.json"
	put(t, indexed, "{} // valid in the index\n")
	testGit(t, "add", "--", indexed)
	if err := os.Rename(".vscode", "moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("moved", ".VSCODE"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"check"}, {"check", indexed}, {"check", ".VSCODE/settings.json"}} {
		if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "invalid JSON at") {
			t.Errorf("%v: expected strict JSON for the renamed directory, got %v", args, err)
		}
	}
	if err := run(t.Context(), []string{"staged"}); err != nil {
		t.Fatalf("staged %s: %v", indexed, err)
	}
}
