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

func TestStagedLiteralPathspecFromSubdirectoryWithAlternateIndex(t *testing.T) {
	initRepo(t)
	put(t, formatterConfig, "# alternate index\n"+string(read(t, formatterConfig)))
	if err := os.Mkdir("sub", 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir("sub")
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")
	t.Setenv("GIT_INDEX_FILE", "alternate.index")
	put(t, "example.go", "package p\nvar X=1\n")
	testGit(t, "add", "--", "../"+formatterConfig, "../go.mod", "example.go")
	if err := run(t.Context(), []string{"staged"}); err == nil || !strings.Contains(err.Error(), `staged "sub/example.go": needs Go formatting`) {
		t.Fatalf("expected staged Go from the alternate index: %v", err)
	}
}

func TestStagedReadsOnlyIndex(t *testing.T) {
	const clean = "package p\n\nvar N = 1\n"
	const dirty = "package p\nvar N=1\n"
	for _, tc := range []struct {
		name, index, worktree string
		wantError             bool
	}{
		{"clean index", clean, dirty, false},
		{"dirty index", dirty, clean, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initRepo(t)
			const path = "space [1].go"
			put(t, path, tc.index)
			testGit(t, "add", "--", path)
			put(t, path, tc.worktree)
			before := read(t, filepath.Join(".git", "index"))
			err := run(t.Context(), []string{"staged"})
			if (err != nil) != tc.wantError || (err != nil && (!strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "stage the intended formatting changes"))) {
				t.Fatalf("staged: %v", err)
			}
			if !bytes.Equal(before, read(t, filepath.Join(".git", "index"))) || string(read(t, path)) != tc.worktree {
				t.Fatal("staged check changed the index or worktree")
			}
		})
	}
}

func TestStagedUsesIndexedFormatterConfig(t *testing.T) {
	initRepo(t)
	const source = `package p

import (
	"bytes"
	"example.com/project"
)
`
	put(t, "grouped.go", source)
	testGit(t, "add", "--", "grouped.go")
	if err := run(t.Context(), []string{"staged"}); err == nil || !strings.Contains(err.Error(), "needs Go formatting") {
		t.Fatalf("expected indexed formatter to reject the import grouping, got %v", err)
	}

	config := string(read(t, formatterConfig))
	put(t, formatterConfig, strings.Replace(config, "    - gci\n", "", 1))
	if err := run(t.Context(), []string{"staged"}); err == nil || !strings.Contains(err.Error(), "needs Go formatting") {
		t.Fatalf("unstaged formatter settings changed the result: %v", err)
	}
	testGit(t, "add", "--", formatterConfig)
	if err := os.Remove(formatterConfig); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"staged"}); err != nil {
		t.Fatalf("indexed configuration should accept the grouping even without a working copy: %v", err)
	}
}

func TestStagedDetectsDeletedOrRenamedFormatterConfig(t *testing.T) {
	for _, args := range [][]string{{"rm", "--", formatterConfig}, {"mv", "--", formatterConfig, "lint.yml"}} {
		t.Run(args[0], func(t *testing.T) {
			initRepo(t)
			setIndexBaseline(t)
			testGit(t, args...)
			if err := run(t.Context(), []string{"staged"}); err == nil || !strings.Contains(err.Error(), formatterConfig+": restore and stage") {
				t.Fatalf("expected the staged check to require the indexed configuration, got %v", err)
			}
		})
	}
}

func setIndexBaseline(t *testing.T) {
	t.Helper()
	testGit(t, "update-ref", "HEAD", indexCommit(t))
}

func indexCommit(t *testing.T) string {
	t.Helper()
	// Create a baseline directly in the temporary repository, bypassing hooks
	// and leaving the worktree and index untouched.
	tree := strings.TrimSpace(string(testGit(t, "write-tree")))
	return strings.TrimSpace(string(testGit(t, "-c", "user.name=Test", "-c", "user.email=test@localhost",
		"-c", "commit.gpgSign=false", "commit-tree", tree, "-m", "fixture")))
}

func TestStagedFormatterConfigWithoutGoSource(t *testing.T) {
	initRepo(t)
	config := string(read(t, formatterConfig))
	put(t, formatterConfig, "no newline")
	if err := run(t.Context(), []string{"staged"}); err != nil {
		t.Fatalf("valid indexed formatter configuration: %v", err)
	}
	testGit(t, "add", "--", formatterConfig)
	put(t, formatterConfig, config)
	if err := run(t.Context(), []string{"staged"}); err == nil || !strings.Contains(err.Error(), `staged ".golangci.yml": expected LF`) {
		t.Fatalf("expected the invalid indexed formatter configuration to fail: %v", err)
	}
}

func TestStagedIgnoresReplacementRefs(t *testing.T) {
	initRepo(t)
	const clean = "package p\n\nvar N = 1\n"
	const dirty = "package p\nvar N=1\n"
	put(t, "head.go", clean)
	testGit(t, "add", "head.go")
	setIndexBaseline(t)
	cleanBlob := strings.TrimSpace(string(testGit(t, "rev-parse", ":head.go")))

	put(t, "head.go", dirty)
	testGit(t, "add", "head.go")
	testGit(t, "replace", "HEAD", indexCommit(t))

	put(t, "blob.go", "package p\nvar N=2\n")
	testGit(t, "add", "blob.go")
	dirtyBlob := strings.TrimSpace(string(testGit(t, "rev-parse", ":blob.go")))
	testGit(t, "replace", dirtyBlob, cleanBlob)

	err := run(t.Context(), []string{"staged"})
	for _, path := range []string{"head.go", "blob.go"} {
		if err == nil || !strings.Contains(err.Error(), `staged "`+path+`": needs Go formatting`) {
			t.Errorf("staged check did not reject unformatted %s: %v", path, err)
		}
	}
}

func TestStagedRenameAndDeletion(t *testing.T) {
	initRepo(t)
	put(t, "old.txt", "package p\nvar N=1\n")
	put(t, "deleted.go", "invalid")
	testGit(t, "add", ".")
	setIndexBaseline(t)
	testGit(t, "mv", "old.txt", "new name.go")
	testGit(t, "rm", "deleted.go")
	err := run(t.Context(), []string{"staged"})
	if err == nil || !strings.Contains(err.Error(), "new name.go") || strings.Contains(err.Error(), "deleted.go") {
		t.Fatalf("staged: %v", err)
	}
}

func TestStagedConflict(t *testing.T) {
	initRepo(t)
	put(t, "file.txt", "contents\n")
	oid := strings.TrimSpace(string(testGit(t, "hash-object", "-w", "file.txt")))
	cmd := exec.CommandContext(t.Context(), "git", "update-index", "--index-info")
	cmd.Stdin = strings.NewReader("100644 " + oid + " 2\tfile.txt\n100644 " + oid + " 3\tfile.txt\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create index conflict: %v: %s", err, out)
	}
	if err := run(t.Context(), []string{"staged"}); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("expected index conflict, got %v", err)
	}
}

func TestStagedText(t *testing.T) {
	initRepo(t)
	put(t, "notes.md", "hard break  \nnext line\n")
	put(t, ".editorconfig", "root = true\r\n")
	put(t, "config.jsonc", "\xef\xbb\xbf{}\n")
	put(t, "config.yaml", "no newline")
	put(t, "file.yml", "invalid utf8 \xff\n")
	put(t, "fragment.go", "var N = 1\n")
	put(t, "syntax.go", "package p\nfunc (\n")
	testGit(t, "add", ".")
	err := run(t.Context(), []string{"staged"})
	if err == nil {
		t.Fatal("invalid staged text passed")
	}
	for _, path := range []string{".editorconfig", "config.jsonc", "config.yaml", "file.yml", "fragment.go", "syntax.go"} {
		if !strings.Contains(err.Error(), path) {
			t.Errorf("missing %q in %v", path, err)
		}
	}
	if strings.Contains(err.Error(), "notes.md") {
		t.Fatal(err)
	}
}

func TestStagedJSONReadsOnlyIndex(t *testing.T) {
	initRepo(t)
	const invalid = "{\"label\": }\n"
	const valid = "{\n  \"label\": \"workspace\", // comment\n}\n"
	const passedPath = "workspace.code-workspace"
	const failedPath = "invalid.jsonc"
	put(t, passedPath, valid)
	put(t, failedPath, invalid)
	testGit(t, "add", "--", passedPath, failedPath)
	put(t, passedPath, invalid)
	put(t, failedPath, valid)
	indexPath := filepath.Join(".git", "index")
	before := read(t, indexPath)
	err := run(t.Context(), []string{"staged"})
	if err == nil || !strings.Contains(err.Error(), `staged "invalid.jsonc": invalid JSONC`) || strings.Contains(err.Error(), passedPath) {
		t.Fatalf("staged: %v", err)
	}
	if !bytes.Equal(before, read(t, indexPath)) || string(read(t, passedPath)) != invalid || string(read(t, failedPath)) != valid {
		t.Fatal("staged JSON check changed the index or worktree")
	}
}

func TestYAMLConflictMarkersInWorktreeAndIndex(t *testing.T) {
	initRepo(t)
	const conflict = "<<<<<<< HEAD\nname: first\n=======\nname: second\n>>>>>>> topic\n"
	const scalarConflict = "<<<<<<< HEAD\nfirst\n=======\nsecond\n>>>>>>> topic\n"
	put(t, "release.yml", "name: valid first document\n---\n"+conflict)
	put(t, "example.yaml", "script: |\n  <<<<<<< HEAD\n  first\n  =======\n  second\n  >>>>>>> topic\n")
	put(t, "literal.yaml", "\"start\n"+scalarConflict+"end\"\n")
	put(t, "tagged.yaml", "é: &example !!str # quoted example\n  'start''s\n"+scalarConflict+"end'\n")
	put(t, "incomplete.yaml", "\"start\n<<<<<<< HEAD\nfirst\n=======\nend\"\n")
	put(t, "mixed-widths.yaml", "\"start\n<<<<<<< HEAD\nfirst\n=========\nsecond\n>>>>>>> topic\nend\"\n")
	put(t, "marker-prefixes.yaml", "\"start\n<<<<<<<HEAD\nfirst\n======= second\n>>>>>>>topic\nend\"\n")
	put(t, "example.md", "hard break  \n```yaml\n"+conflict+"```\n")
	testGit(t, "add", ".")
	for _, mode := range []string{"check", "staged"} {
		err := run(t.Context(), []string{mode})
		if err == nil {
			t.Fatalf("%s accepted YAML conflict markers", mode)
		}
		for _, want := range []string{
			`release.yml": leftover Git conflict markers at line 3`,
			`literal.yaml": leftover Git conflict markers at line 2`,
			`tagged.yaml": leftover Git conflict markers at line 3`,
		} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: expected %q in error, got %v", mode, want, err)
			}
		}
		for _, path := range []string{"example.yaml", "incomplete.yaml", "mixed-widths.yaml", "marker-prefixes.yaml", "example.md"} {
			if strings.Contains(err.Error(), path) {
				t.Errorf("%s should accept %q: %v", mode, path, err)
			}
		}
	}
	put(t, "release.yml", "name: fixed in working tree\n")
	if err := run(t.Context(), []string{"check", "release.yml"}); err != nil {
		t.Fatalf("working-tree check should accept the fixed YAML: %v", err)
	}
	if err := run(t.Context(), []string{"staged"}); err == nil || !strings.Contains(err.Error(), `staged "release.yml": leftover Git conflict markers at line 3`) {
		t.Fatalf("staged check should still reject the indexed version: %v", err)
	}
}

func TestStagedYAMLConflictFromGit(t *testing.T) {
	initRepo(t)
	const quoted = "message: \"start\nbefore\n%s\nafter\nend\"\n"
	put(t, "ours", strings.Replace(quoted, "%s", "first", 1))
	put(t, "base", strings.Replace(quoted, "%s", "parent", 1))
	put(t, "theirs", strings.Replace(quoted, "%s", "second", 1))
	// #nosec G204 -- Merge arguments are fixed for this temporary Git fixture.
	cmd := exec.CommandContext(t.Context(), "git", "merge-file", "-p", "-L", "HEAD", "-L", "base", "-L", "topic", "ours", "base", "theirs")
	merged, err := cmd.Output()
	if exitErr, ok := errors.AsType[*exec.ExitError](err); !ok || exitErr.ExitCode() != 1 {
		t.Fatalf("expected one conflict from git merge-file, got %v: %s", err, merged)
	}
	put(t, "conflicted.yaml", string(merged))
	testGit(t, "add", "--", "conflicted.yaml")
	const want = `staged "conflicted.yaml": leftover Git conflict markers at line 3`
	if err := run(t.Context(), []string{"staged"}); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("expected staged YAML conflict to be rejected, got %v\n%s", err, merged)
	}
}

func TestCheckYAMLConflictMarkersVariants(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{
			"standard",
			"message: \"start\n<<<<<<< HEAD\nfirst\n=======\nsecond\n>>>>>>> topic\nend\"\n",
			"leftover Git conflict markers at line 2",
		},
		{
			"custom width",
			"message: \"start\n<<<<<<<<< HEAD\nfirst\n=========\nsecond\n>>>>>>>>> topic\nend\"\n",
			"leftover Git conflict markers at line 2",
		},
		{
			"diff3",
			"message: \"start\nbefore\n<<<<<<<<< HEAD\nfirst\n||||||||| base\nparent\n=========\nsecond\n>>>>>>>>> topic\nend\"\n",
			"leftover Git conflict markers at line 3",
		},
		{
			"narrow zdiff3",
			"message: \"start\nbefore\n< HEAD\nfirst\n| base\nparent\n=\nsecond\n> topic\nend\"\n",
			"leftover Git conflict markers at line 3",
		},
		{
			"indented block scalar",
			"script: |\n  <<<<<<< HEAD\n  first\n  =======\n  second\n  >>>>>>> topic\n",
			"",
		},
		{
			"unclosed",
			"\"start\n<<<<<<< HEAD\nfirst\n=======\nend\"\n",
			"",
		},
		{
			"mismatched widths",
			"\"start\n<<<<<<< HEAD\nfirst\n=========\nsecond\n>>>>>>> topic\nend\"\n",
			"",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkYAMLConflictMarkers([]byte(tc.src))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else if err == nil || err.Error() != tc.want {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}
