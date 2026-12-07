package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
)

func TestDestinationAliasesAllowSeparateHardLinks(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := root.WriteFile("one", []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.Link("one", "two"); err != nil {
		t.Skipf("volume does not support hard links: %v", err)
	}
	paths := make(pathInventory)
	for _, name := range []string{"one", "two"} {
		if _, err := paths.inspect(root, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkPathAliases(root, paths); err != nil {
		t.Fatalf("distinct hard-linked directory entries: %v", err)
	}
}

func TestPublishFileWithoutLockDirectory(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	// The lock directory is unavailable. Publication needs only the asset directory.
	if err := root.Mkdir("assets", 0750); err != nil {
		t.Fatal(err)
	}
	if err := publishFile(root, "assets/file", []byte("new"), nil, false); err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(root.FS(), "assets")
	if err != nil || len(entries) != 1 || entries[0].Name() != "file" {
		t.Fatalf("published entries %v: %v", entries, err)
	}
	assertLayoutFile(t, root, "assets/file", []byte("new"))
}

func seedLayout(t *testing.T, files snapshot) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	writeLayoutFile(t, root, lockName, files.manifest())
	for name, value := range files {
		writeLayoutFile(t, root, name, value)
	}
	return root
}

func writeLayoutFile(t *testing.T, root *os.Root, name string, value []byte) {
	t.Helper()
	if err := root.MkdirAll(path.Dir(name), 0750); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(name, value, 0600); err != nil {
		t.Fatal(err)
	}
}

func assertLayoutFile(t *testing.T, root *os.Root, name string, want []byte) {
	t.Helper()
	got, err := root.ReadFile(name)
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("%s = %q, want %q, error %v", name, got, want, err)
	}
}

func TestAliasesBetweenNewFilesArePreflighted(t *testing.T) {
	dest := seedLayout(t, snapshot{".editorconfig": []byte("before")})
	if _, err := dest.Stat(".EditorConfig"); errors.Is(err, fs.ErrNotExist) {
		t.Skip("case-sensitive volume")
	} else if err != nil {
		t.Fatal(err)
	}
	paths := make(pathInventory)
	for _, name := range []string{"future/FILE", "future/file"} {
		if _, err := paths.inspect(dest, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkPathAliases(dest, paths); err == nil || !strings.Contains(err.Error(), "future/file") || !strings.Contains(err.Error(), "future/FILE") {
		t.Fatalf("expected conflicting new paths, got %v", err)
	}
	if _, err := dest.Lstat("future"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("created directory during preflight: %v", err)
	}
}

func TestPublishRejectsChangesAfterPreflight(t *testing.T) {
	dest := seedLayout(t, snapshot{"managed": []byte("local")})
	for _, existed := range []bool{true, false} {
		if err := publishFile(dest, "managed", []byte("next"), []byte("old"), existed); err == nil {
			t.Fatalf("concurrent edit lost (previously existed: %v)", existed)
		}
	}
	assertLayoutFile(t, dest, "managed", []byte("local"))
	entries, err := fs.ReadDir(dest.FS(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".foundation-sync-") {
			t.Errorf("unexpected temporary entry %q", e.Name())
		}
	}
}
