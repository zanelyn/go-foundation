package architecture

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSourceInventory(t *testing.T) {
	tree := fstest.MapFS{
		"go.mod":           {Data: []byte("module example.test/source")},
		"pkg/code.go":      {Data: []byte("package pkg")},
		".work/scratch.go": {}, "_templates/plain.go": {}, "unowned/_example.go": {},
		"fixtures/testdata/input.go": {}, "vendor/example.test/thirdparty/go.mod": {},
		"frontend/node_modules/example/go.mod": {}, "unowned/assets/schema.sql": {},
	}
	p := Policy{Modules: []Module{{Directory: ".", Path: "example.test/source", Packages: []Package{{Directory: Exact("pkg")}}}}}
	_, err := p.scan(tree)
	checkError(t, err, "")
	tree["unowned/generated.go"] = &fstest.MapFile{Data: []byte("// Code generated; DO NOT EDIT.\npackage ignored")}
	tree["another/windows_test.go"] = &fstest.MapFile{Data: []byte("//go:build optional\n\npackage another_test")}
	_, err = p.scan(boundaryErrorFS{tree})
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("expected module lookup error, got %v", err)
	}
	for _, want := range []string{"pkg/go.mod", "unowned/generated.go", "another/windows_test.go"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, missing %q", err, want)
		}
	}
}

func TestImportOfTestOnlyPackage(t *testing.T) {
	const module = "example.test/source"
	const suite = module + "/suite"
	p := Policy{Modules: []Module{{Directory: ".", Path: module, Packages: []Package{
		{Directory: Exact("app"), Imports: Access{Allow: []Scope{Exact(suite)}}},
		{Directory: Exact("suite")},
	}}}}
	for _, tc := range []struct {
		name, file, pkg      string
		withoutInternalTests bool
		wantError            bool
	}{
		{"same-directory external test", "suite/external_test.go", "checks_test", false, false},
		{"external test without internal tests", "suite/external_test.go", "checks_test", true, true},
		{"external test of a different package", "suite/external_test.go", "other_test", false, true},
		{"production source", "app/optional_js_wasm.go", "app", false, true},
		{"cross-directory external test", "app/import_test.go", "app_test", false, true},
		{"cross-directory internal test", "app/internal_test.go", "app", false, true},
		{"same-directory internal test", "suite/internal_test.go", "checks", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := fstest.MapFS{
				"go.mod":     {Data: []byte("module " + module)},
				"app/app.go": {Data: []byte("package app")},
				tc.file:      {Data: []byte("package " + tc.pkg + "\nimport _ \"" + suite + "\"")},
			}
			if !tc.withoutInternalTests {
				tree["suite/helper_test.go"] = &fstest.MapFile{Data: []byte("package checks")}
			}
			_, err := p.scan(tree)
			if !tc.wantError {
				checkError(t, err, "")
				return
			}
			want := tc.file + ": local import has no production source package " + suite
			if err == nil || err.Error() != want {
				t.Fatalf("error = %v, want %q", err, want)
			}
		})
	}
}

type boundaryErrorFS struct{ fstest.MapFS }

func TestCheckFileOSPath(t *testing.T) {
	const module = "example.test/source"
	p := Policy{Modules: []Module{{Directory: ".", Path: module, Packages: []Package{
		{Directory: Exact(".")},
		{Directory: Exact("app"), Imports: Access{Allow: []Scope{Exact(module + "/lib")}}},
		{Directory: Exact("lib")},
	}}}}
	src := []byte("package app\nimport _ \"" + module + "/lib\"\n")
	checkError(t, p.CheckFile(filepath.Join("app", "service.go"), src), "")
}

func TestStaleAllowRespectsModuleBoundary(t *testing.T) {
	const root = "example.test/root"
	const nested = root + "/sub"
	tree := fstest.MapFS{
		"go.mod":          {Data: []byte("module " + root)},
		"app/app.go":      {Data: []byte("package app")},
		"sub/go.mod":      {Data: []byte("module " + nested)},
		"sub/tool/cmd.go": {Data: []byte("package tool")},
	}
	allowPolicy := Policy{Modules: []Module{
		{Directory: ".", Path: root, Packages: []Package{
			{Directory: Exact("app"), Imports: Access{Allow: []Scope{Subtree(root + "/sub/tool")}}},
		}},
		{Directory: "sub", Path: nested, Packages: []Package{{Directory: Exact("tool")}}},
	}}
	// Matching a registered child module directly is valid because moduleFor(ref.Path) == nested.
	_, err := allowPolicy.scan(tree)
	checkError(t, err, "")

	// A subtree Allow rooted in the parent module cannot allow packages in a nested module.
	allowPolicy.Modules[0].Packages[0].Imports.Allow = []Scope{Subtree(root + "/migrated")}
	tree["migrated/go.mod"] = &fstest.MapFile{Data: []byte("module " + root + "/migrated/nested")}
	tree["migrated/pkg/p.go"] = &fstest.MapFile{Data: []byte("package pkg")}
	allowPolicy.Modules = append(allowPolicy.Modules, Module{
		Directory: "migrated", Path: root + "/migrated/nested",
		Packages: []Package{{Directory: Exact("pkg")}},
	})
	_, err = allowPolicy.scan(tree)
	checkError(t, err, "stale local dependency reference "+root+"/migrated")

	// Deny scopes apply across modules and remain valid for the same subtree.
	allowPolicy.Modules[0].Packages[0].Imports.Allow = nil
	allowPolicy.Modules[0].Packages[0].Imports.Deny = []Scope{Subtree(root + "/migrated")}
	_, err = allowPolicy.scan(tree)
	checkError(t, err, "")
}

func TestValidateRejectsWildcardInPathSegment(t *testing.T) {
	p := Policy{Modules: []Module{{
		Directory: ".", Path: "example.test/root",
		Packages: []Package{{Directory: Exact("media...api")}},
	}}}
	checkError(t, p.validate(), "invalid or conflicting package declaration")
}

func TestBatchPatternsSplitsWithinLimit(t *testing.T) {
	patterns := []string{"./pkg/alpha", "./pkg/beta", "./pkg/gamma", "./pkg/delta"}
	batches := batchPatterns(patterns, 28)
	if len(batches) < 2 {
		t.Fatalf("expected multiple batches, got %v", batches)
	}
	var combined []string
	for _, b := range batches {
		combined = append(combined, b...)
	}
	if strings.Join(combined, ",") != strings.Join(patterns, ",") {
		t.Fatalf("combined = %v, want %v", combined, patterns)
	}
}

func (f boundaryErrorFS) Stat(name string) (fs.FileInfo, error) {
	if name == "pkg/go.mod" {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrPermission}
	}
	return f.MapFS.Stat(name)
}
