package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestJSONSyntax(t *testing.T) {
	const relaxed = `{
  // A line comment can contain quotes and block comment markers: " /*
  "https://example.org/path/*text*/": "escaped quote: \" // and backslash: \\",
  "items": [/* block
  comment */ 1, /* after the trailing comma */],
} // end of document
`
	for _, tc := range []struct {
		name, path, contents, errorText string
	}{
		{"strict JSON", "config.json", " { \t\"items\":[1,2] } \n", ""},
		{"strict comments", "config.json", "{} // comment\n", "invalid JSON at line 1, byte column 4"},
		{"strict trailing comma", "config.json", "{\"a\": 1,}\n", "invalid JSON"},
		{"other settings file", "service/settings.json", relaxed, "invalid JSON"},
		{"other VS Code JSON", ".vscode/config.json", relaxed, "invalid JSON"},
		{"empty JSON", "empty.json", "", "invalid JSON"},
		{"multiple JSON values", "config.json", "{}\n[]\n", "invalid JSON at line 2, byte column 1"},
		{"JSONC extensions", "config.jsonc", relaxed, ""},
		{"VS Code settings", ".vscode/settings.json", relaxed, ""},
		{"VS Code extension recommendations", ".vscode/extensions.json", relaxed, ""},
		{"VS Code launch configuration", "app/.vscode/launch.json", relaxed, ""},
		{"VS Code tasks", ".vscode/tasks.json", relaxed, ""},
		{"VS Code MCP configuration", ".vscode/mcp.json", relaxed, ""},
		{"VS Code workspace", "app.code-workspace", relaxed, ""},
		{"VS Code snippets", ".vscode/example.code-snippets", relaxed, ""},
		{"just comments", "config.jsonc", "/* no value */\n", "invalid JSONC"},
		{"unterminated comment", "config.jsonc", "{} /* never closed\n", "unterminated block comment at byte 4"},
		{"unterminated string", "config.jsonc", "\"unclosed //\n", "invalid JSONC"},
		{"invalid escape", "config.jsonc", "\"invalid \\q\"\n", "invalid JSONC"},
		{"adjacent tokens across comment", "config.jsonc", "[1/**/2]\n", "invalid JSONC"},
		{"missing array value", "config.jsonc", "[, /* missing value */]\n", "invalid JSONC"},
		{"missing object property", "config.jsonc", "{,}\n", "invalid JSONC"},
		{"missing object value", "config.jsonc", "{\"key\":,}\n", "invalid JSONC"},
		{"repeated comma", "config.jsonc", "[1, /* first comma */ ,]\n", "invalid JSONC"},
		{"source position after comment", "config.jsonc", "[/* first\n line */ 1 2]\n", "invalid JSONC at line 2, byte column 12"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := formatter{}.checkContents(t.Context(), tc.path, []byte(tc.contents))
			if tc.errorText == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.errorText) {
				t.Fatalf("got %v, want error containing %q", err, tc.errorText)
			}
		})
	}
}

func TestWorktreeTextChecksBeforeStaging(t *testing.T) {
	initRepo(t)
	const invalid = "{\"label\": }\n"
	put(t, ".gitignore", "ignored.json\n")
	put(t, "ignored.json", invalid)
	put(t, "settings.json", "{}\n")
	put(t, "notes.md", "intentional hard break  \nnext line\n")
	testGit(t, "add", "--", "settings.json")
	put(t, "settings.json", invalid)
	put(t, "query.sql", "SELECT 1")

	before := read(t, filepath.Join(".git", "index"))
	if err := run(t.Context(), []string{"staged"}); err != nil {
		t.Fatalf("staged valid JSON: %v", err)
	}
	err := run(t.Context(), []string{"check"})
	if err == nil || !strings.Contains(err.Error(), "settings.json") || !strings.Contains(err.Error(), "query.sql") ||
		strings.Contains(err.Error(), "notes.md") || strings.Contains(err.Error(), "ignored.json") {
		t.Fatalf("worktree check: %v", err)
	}
	if err := run(t.Context(), []string{"check", "settings.json"}); err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Fatalf("scoped JSON check: %v", err)
	}
	if string(read(t, "settings.json")) != invalid || !bytes.Equal(read(t, filepath.Join(".git", "index")), before) {
		t.Fatal("worktree check changed the index or source")
	}
}

func TestWorktreeVSCodeJSONPaths(t *testing.T) {
	initRepo(t)
	const contents = "{\n  // VS Code settings\n  \"editor.formatOnSave\": true,\n}\n"
	const name = "settings.json"
	const dir = ".vscode"
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	put(t, path, contents)
	windowsAliases := runtime.GOOS == "windows" && caseInsensitiveDirectory(t)
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	absolute := filepath.Join(root, path)
	for _, args := range [][]string{{"check"}, {"check", path}, {"check", absolute}} {
		if err := run(t.Context(), args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if windowsAliases {
		alias := filepath.Join(".VSCODE", "SETTINGS.JSON")
		for _, path := range []string{alias, filepath.Join(root, alias)} {
			if err := run(t.Context(), []string{"check", path}); err != nil {
				t.Errorf("check %q: %v", path, err)
			}
		}
	}
	put(t, name, contents)
	if err := run(t.Context(), []string{"check", name}); err == nil || !strings.Contains(err.Error(), "invalid JSON at") {
		t.Fatalf("expected strict JSON outside .vscode, got %v", err)
	}
	outside := filepath.Join(t.TempDir(), dir)
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	outsidePath := filepath.Join(outside, name)
	put(t, outsidePath, contents)
	if err := run(t.Context(), []string{"check", outsidePath}); err == nil || !strings.Contains(err.Error(), "invalid JSON at") {
		t.Fatalf("expected strict JSON outside the repository, got %v", err)
	}
	if windowsAliases {
		alias := filepath.Join(filepath.Dir(outside), ".VSCODE", "SETTINGS.JSON")
		if err := run(t.Context(), []string{"check", alias}); err == nil || !strings.Contains(err.Error(), "invalid JSON at") {
			t.Errorf("expected strict JSON for %q outside the repository, got %v", alias, err)
		}
	}
	t.Run("inside .vscode", func(t *testing.T) {
		t.Chdir(dir)
		paths := []string{name, absolute}
		if windowsAliases {
			paths = append(paths, strings.ToUpper(name))
		}
		for _, path := range paths {
			if err := run(t.Context(), []string{"check", path}); err != nil {
				t.Errorf("check %q from .vscode: %v", path, err)
			}
		}
		if err := (formatter{root: "."}).worktree(t.Context(), []string{name}, false); err == nil || !strings.Contains(err.Error(), "invalid JSON at") {
			t.Fatalf("expected strict JSON at the root of a repository named .vscode: %v", err)
		}
	})
}

func TestVSCodeJSONUsesActualPathCase(t *testing.T) {
	initRepo(t)
	const dir = ".VSCODE"
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const path = ".VSCODE/settings.json"
	put(t, path, "{} // This file requires strict JSON.\n")
	testGit(t, "add", "--", path)
	for _, args := range [][]string{{"check"}, {"check", path}, {"staged"}} {
		if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "invalid JSON at") {
			t.Errorf("%v: expected strict JSON for %q, got %v", args, path, err)
		}
	}
	if runtime.GOOS == "windows" && caseInsensitiveDirectory(t) {
		alias := filepath.Join(".vscode", "settings.json")
		if err := run(t.Context(), []string{"check", alias}); err == nil || !strings.Contains(err.Error(), "invalid JSON at") {
			t.Errorf("check %q: expected strict JSON for %q, got %v", alias, path, err)
		}
	}
}
