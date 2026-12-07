package main

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func release(t *testing.T) snapshot {
	t.Helper()
	next, err := embeddedAssets()
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func previousRelease(next snapshot) snapshot {
	before := maps.Clone(next)
	before[".editorconfig"] = []byte("older config\n")
	before["AGENTS.md"] = []byte("# older rules\n")
	before["engineering/tasks.yaml"] = []byte("version: \"3\"\n")
	return before
}

func TestCommandInitAndCheck(t *testing.T) {
	next := release(t)
	dest := seedLayout(t, snapshot{"AGENTS.md": next["AGENTS.md"], "unmanaged": []byte("keep")})
	if err := dest.Remove(lockName); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"init", "-root", dest.Name()}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-root", dest.Name(), "check"}); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(dest.Name(), "engineering"))
	if err := run([]string{"check"}); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dest.Name())
	if err := run([]string{"check"}); err != nil {
		t.Fatal(err)
	}
	assertLayoutFile(t, dest, "unmanaged", []byte("keep"))
	assertLayoutFile(t, dest, lockName, next.manifest())
	writeLayoutFile(t, dest, ".editorconfig", []byte("local edit"))
	changed := maps.Clone(next)
	changed[".editorconfig"] = []byte("local edit")
	writeLayoutFile(t, dest, lockName, changed.manifest())
	if err := run([]string{"check"}); err == nil {
		t.Fatal("accepted a self-consistent local edit")
	}
	writeLayoutFile(t, dest, ".editorconfig", next[".editorconfig"])
	if err := run([]string{"check"}); err == nil {
		t.Fatal("accepted a stale manifest")
	}
	if err := run([]string{"lock"}); err == nil {
		t.Fatal("unexpected lock command")
	}
	if err := run([]string{"init"}); err == nil {
		t.Fatal("overwrote a previous lock")
	}
	assertLayoutFile(t, dest, lockName, changed.manifest())
}

func TestInitRejectsExistingConflictBeforeWriting(t *testing.T) {
	for _, tc := range []struct{ name, kind string }{
		{"engineering/tasks.yaml", "edit"}, {"AGENTS.md", "directory"}, {"docs", "file"}, {"docs", "link"}, {"AGENTS.md", "link"}, {lockName, "link"},
	} {
		t.Run(tc.name+"_"+tc.kind, func(t *testing.T) {
			dest := seedLayout(t, snapshot{"unmanaged": []byte("keep")})
			if err := dest.Remove(lockName); err != nil {
				t.Fatal(err)
			}
			switch tc.kind {
			case "directory":
				if err := dest.Mkdir(tc.name, 0750); err != nil {
					t.Fatal(err)
				}
			case "link":
				if err := dest.Symlink("unmanaged", tc.name); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			default:
				writeLayoutFile(t, dest, tc.name, []byte("mine"))
			}
			if err := run([]string{"init", "-root", dest.Name()}); err == nil {
				t.Fatal("expected preflight conflict")
			}
			if _, err := dest.Stat(".editorconfig"); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("preflight created an asset: %v", err)
			}
			assertLayoutFile(t, dest, "unmanaged", []byte("keep"))
			if tc.kind == "edit" || tc.kind == "file" {
				assertLayoutFile(t, dest, tc.name, []byte("mine"))
			}
		})
	}
}

func TestSyncProtectsLocalChangesAndResumes(t *testing.T) {
	next := release(t)
	old := previousRelease(next)
	for _, stage := range []string{"initial", "partially updated", "lock pending"} {
		t.Run(stage, func(t *testing.T) {
			dest := seedLayout(t, old)
			writeLayoutFile(t, dest, "engineering/local.go", []byte("keep"))
			if stage == "partially updated" || stage == "lock pending" {
				writeLayoutFile(t, dest, ".editorconfig", next[".editorconfig"])
				writeLayoutFile(t, dest, "AGENTS.md", next["AGENTS.md"])
			}
			if stage == "lock pending" {
				writeLayoutFile(t, dest, "engineering/tasks.yaml", next["engineering/tasks.yaml"])
			}
			if err := run([]string{"sync", "-root", dest.Name()}); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"check", "-root", dest.Name()}); err != nil {
				t.Fatal(err)
			}
			assertLayoutFile(t, dest, "engineering/local.go", []byte("keep"))
		})
	}
	for _, name := range []string{".editorconfig", "engineering/tasks.yaml", "AGENTS.md"} {
		t.Run("conflict "+name, func(t *testing.T) {
			dest := seedLayout(t, old)
			writeLayoutFile(t, dest, name, []byte("local edit"))
			if err := update(dest, next, false); err == nil {
				t.Fatal("accepted local changes")
			}
			assertLayoutFile(t, dest, lockName, old.manifest())
			if name != ".editorconfig" {
				assertLayoutFile(t, dest, ".editorconfig", old[".editorconfig"])
			}
			assertLayoutFile(t, dest, name, []byte("local edit"))
		})
	}
	t.Run("local deletion", func(t *testing.T) {
		dest := seedLayout(t, old)
		if err := dest.Remove("docs/AGENTS.md"); err != nil {
			t.Fatal(err)
		}
		if err := update(dest, next, false); err == nil {
			t.Fatal("accepted a local deletion")
		}
		assertLayoutFile(t, dest, lockName, old.manifest())
		assertLayoutFile(t, dest, ".editorconfig", old[".editorconfig"])
	})
	t.Run("replaced by directory", func(t *testing.T) {
		dest := seedLayout(t, old)
		if err := dest.Remove("AGENTS.md"); err != nil {
			t.Fatal(err)
		}
		if err := dest.Mkdir("AGENTS.md", 0750); err != nil {
			t.Fatal(err)
		}
		if err := update(dest, next, false); err == nil || !strings.Contains(err.Error(), "AGENTS.md") {
			t.Fatalf("expected directory conflict, got %v", err)
		}
		assertLayoutFile(t, dest, lockName, old.manifest())
		assertLayoutFile(t, dest, ".editorconfig", old[".editorconfig"])
	})
}

func TestLockEntriesRejectsMalformedManifests(t *testing.T) {
	next := release(t)
	old := previousRelease(next)
	oldLock := old.manifest()
	first, _, _ := bytes.Cut(oldLock, []byte("\n"))
	firstName, firstDigest, _ := strings.Cut(string(first), "  ")
	replaceFirstDigest := func(digest string) []byte {
		return bytes.Replace(oldLock, []byte(firstName+"  "+firstDigest), []byte(firstName+"  "+digest), 1)
	}
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"empty", nil, "complete foundation asset set"},
		{"truncated", oldLock[len(first)+1:], "complete foundation asset set"},
		{"extra line", append(bytes.Clone(oldLock), append(bytes.Clone(first), '\n')...), "invalid order"},
		{"retired path", bytes.ReplaceAll(oldLock, []byte("engineering/tasks.yaml"), []byte("tools/tasks.yaml")), "unknown or malformed"},
		{"unknown path", bytes.ReplaceAll(oldLock, []byte("engineering/tasks.yaml"), []byte("tools/local.go")), "unknown or malformed"},
		{"short digest", replaceFirstDigest(firstDigest[:len(firstDigest)-1]), "invalid digest"},
		{"long digest", replaceFirstDigest("0" + firstDigest), "invalid digest"},
		{"non-hex digest", replaceFirstDigest("g" + firstDigest[1:]), "invalid digest"},
		{"uppercase digest", replaceFirstDigest("A" + firstDigest[1:]), "invalid digest"},
		{"unsorted", append(append(bytes.Clone(oldLock[len(first)+1:]), first...), '\n'), "invalid order"},
		{"case alias", bytes.ReplaceAll(oldLock, []byte("AGENTS.md"), []byte("agents.md")), "unknown or malformed"},
		{"escape", bytes.ReplaceAll(oldLock, []byte("engineering/tasks.yaml"), []byte("../secret")), "unknown or malformed"},
		{"metadata", bytes.ReplaceAll(oldLock, []byte("engineering/tasks.yaml"), []byte(".git/config")), "unknown or malformed"},
		{"lock itself", bytes.ReplaceAll(oldLock, []byte("engineering/tasks.yaml"), []byte(lockName)), "unknown or malformed"},
		{"duplicate", bytes.ReplaceAll(oldLock, []byte("engineering/tasks.yaml"), []byte("AGENTS.md")), "invalid order"},
		{"unterminated", bytes.TrimSuffix(oldLock, []byte("\n")), "unterminated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := lockEntries(tc.data, next); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("lockEntries = %v, want %q", err, tc.want)
			}
		})
	}

	dest := seedLayout(t, old)
	corrupt := replaceFirstDigest("g" + firstDigest[1:])
	writeLayoutFile(t, dest, lockName, corrupt)
	if err := update(dest, next, false); err == nil || !strings.Contains(err.Error(), "invalid digest") {
		t.Fatalf("update = %v, want invalid digest", err)
	}
	assertLayoutFile(t, dest, lockName, corrupt)
	assertLayoutFile(t, dest, ".editorconfig", old[".editorconfig"])
}

func TestRejectsForeignCaseSpelling(t *testing.T) {
	next := release(t)
	dest := seedLayout(t, next)
	if _, err := dest.Stat("agents.md"); errors.Is(err, fs.ErrNotExist) {
		t.Skip("case-sensitive volume")
	} else if err != nil {
		t.Fatal(err)
	}
	if err := dest.Remove("AGENTS.md"); err != nil {
		t.Fatal(err)
	}
	writeLayoutFile(t, dest, "agents.md", next["AGENTS.md"])
	for _, op := range []string{"check", "sync"} {
		if err := run([]string{op, "-root", dest.Name()}); err == nil || !strings.Contains(err.Error(), "alias") {
			t.Fatalf("%s: %v", op, err)
		}
	}
}

func TestDiscoverConsumerRoot(t *testing.T) {
	for _, tc := range []struct{ name, repo, marker, subdir string }{
		{"named engineering", "engineering", "directory", "."},
		{"nested invocation", "repo", "directory", "cmd/nested"},
		{"linked worktree", "worktree", "gitfile", "engineering/architecture"},
		{"source export", "export", "lock", "vendor/nested"},
		{"plain directory", "plain", "", "."},
		{"plain engineering entry", "plain", "", "engineering"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			repo := filepath.Join(parent, tc.repo)
			cwd := filepath.Join(repo, tc.subdir)
			if err := os.MkdirAll(cwd, 0750); err != nil {
				t.Fatal(err)
			}
			if tc.marker != "" {
				// The inner marker must win over an enclosing Git checkout.
				if err := os.Mkdir(filepath.Join(parent, ".git"), 0750); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.marker {
			case "directory":
				if err := os.Mkdir(filepath.Join(repo, ".git"), 0750); err != nil {
					t.Fatal(err)
				}
			case "gitfile":
				if err := os.WriteFile(filepath.Join(repo, ".git"), []byte("gitdir: ../main/.git/worktrees/sample\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "lock":
				if err := run([]string{"init", "-root", repo}); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(cwd)
			if tc.marker != "lock" {
				if err := run([]string{"init"}); err != nil {
					t.Fatal(err)
				}
			}
			if err := run([]string{"check", "-root", repo}); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"check"}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
