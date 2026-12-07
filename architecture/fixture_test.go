package architecture

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const catalog = "example.test/catalog"
const keyring = "drivers.test/keyring"

func checkError(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func writeFixture(t *testing.T, root, name, source string) {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(source+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Representative multi-module policy across a catalog library, a desktop client
// module and its credential provider. Private implementations are owned by web
// without registering each leaf. The adapter intentionally exports framework types.
func catalogPolicy() Policy {
	const cli = catalog + "/cmd/desktop"
	std := &Access{}
	framework := Access{Allow: []Scope{Exact(catalog + "/framework")}}
	server := Access{Any: true, Deny: []Scope{Subtree(keyring)}}
	desktop := Access{Allow: []Scope{Exact(keyring)}}
	return Policy{
		Independent: true, Deny: []Scope{Subtree("database/sql")},
		Targets: []Target{{OS: "linux", Arch: "amd64"}, {OS: "windows", Arch: "amd64"}, {OS: "darwin", Arch: "amd64"}},
		Modules: []Module{
			{Directory: ".", Path: catalog, Packages: []Package{
				{Directory: Exact("."), Closure: std, PublicAPI: std},
				{Directory: Exact("web"), TestImports: framework.Allow, Closure: std, PublicAPI: std},
				{Directory: Exact("webhook"), Closure: std, PublicAPI: std},
				{Directory: Subtree("server"), Imports: framework, Closure: &server},
				{Directory: Exact("server/admin"), Closure: &server},
				{Directory: Exact("framework"), Imports: desktop},
				{Directory: Exact("adapter"), Imports: framework, Closure: &Access{Any: true}, PublicAPI: &framework},
			}},
			{Directory: "drivers", Path: keyring, Packages: []Package{{Directory: Exact(".")}}},
			{Directory: "cmd/desktop", Path: cli, Packages: []Package{{Directory: Exact("."), Imports: desktop, Closure: &desktop}}},
		},
	}
}

func catalogFixture(t *testing.T) (string, Policy) {
	t.Helper()
	root := t.TempDir()
	const cli = catalog + "/cmd/desktop"
	files := map[string]string{
		"go.mod":                       "module " + catalog + "\ngo 1.27\nrequire " + keyring + " v0.0.0\nreplace " + keyring + " => ./drivers",
		"core.go":                      "package catalog\ntype Key string",
		"web/web.go":                   "package web\nimport _ \"" + catalog + "/web/internal/session\"",
		"web/internal/session/s.go":    "package session\ntype Item int",
		"web/internal/tokens/token.go": "package tokens\ntype Value int",
		"web/test_test.go":             "package web_test\nimport _ \"" + catalog + "/framework\"",
		"webhook/hook.go":              "package webhook",
		"server/server.go":             "package server\nimport _ \"" + catalog + "/framework\"",
		"server/admin/admin.go":        "package admin",
		"framework/type.go":            "package framework\ntype Request struct{}",
		"adapter/adapt.go":             "package adapter\nimport \"" + catalog + "/framework\"\nfunc Handle(framework.Request) {}",
		"drivers/go.mod":               "module " + keyring + "\ngo 1.27",
		"drivers/key.go":               "package keyring\ntype Item string",
		"cmd/desktop/go.mod":           "module " + cli + "\ngo 1.27\nrequire " + keyring + " v0.0.0\nreplace " + keyring + " => ../../drivers",
		"cmd/desktop/main.go":          "package main\nimport _ \"" + keyring + "\"\nfunc main() {}",
	}
	for file, data := range files {
		writeFixture(t, root, file, data)
	}
	return root, catalogPolicy()
}

func TestCatalogProfiles(t *testing.T) {
	// Caller flags must not change which source the architecture check compiles.
	t.Setenv("GOFLAGS", "-overlay=missing-overlay.json")
	root, policy := catalogFixture(t)
	var report bytes.Buffer
	checkError(t, Check(t.Context(), root, policy, &report), "")
	for _, want := range []string{catalog + ": checked source in 9 packages", keyring + ": checked source in 1 package",
		catalog + "/cmd/desktop: checked source in 1 package", catalog + ": checked windows/amd64", catalog + "/cmd/desktop: checked darwin/amd64"} {
		if !strings.Contains(report.String(), want) {
			t.Errorf("report missing %q:\n%s", want, report.String())
		}
	}
	// A permitted intermediate package only links the credential provider
	// on Windows. The linked server must still reject it.
	writeFixture(t, root, "framework/store_windows.go", "package framework\nimport _ \""+keyring+"\"")
	checkError(t, Check(t.Context(), root, policy, io.Discard), "windows/amd64: "+catalog+"/server links forbidden dependency "+keyring)
	if err := os.Remove(filepath.Join(root, "framework/store_windows.go")); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "adapter/leak_darwin.go", "package adapter\ntype hidden int\ntype Alias[T any] = int\ntype Leak = Alias[hidden]")
	checkError(t, Check(t.Context(), root, policy, io.Discard), "darwin/amd64: "+catalog+"/adapter.Leak: public signature exposes")
	writeFixture(t, root, "adapter/internal/storage/row.go", "package storage\ntype Row struct{}")
	writeFixture(t, root, "adapter/leak_darwin.go", "package adapter\nimport \""+catalog+"/adapter/internal/storage\"\ntype Leak = storage.Row")
	api := policy.Modules[0].Packages[6].PublicAPI
	api.Allow = append(api.Allow, Exact(catalog+"/adapter/internal/storage"))
	checkError(t, Check(t.Context(), root, policy, io.Discard), "public signature exposes type "+catalog+"/adapter/internal/storage.Row")
}

func TestCatalogSourceOwnership(t *testing.T) {
	p := catalogPolicy()
	for _, tc := range []struct{ file, dep, want string }{
		{"web/lib.go", catalog + "/web/internal/session", ""},
		{"web/internal/new/internal/deep/use.go", catalog + "/web/internal/session", ""},
		{"webhook/hook.go", catalog + "/web/internal/session", "may not import"},
		{"web/internal/new/helper.go", catalog + "/web/internal/session/internal/deep", "may not import"},
		{"webextra/untagged.go", "", "unregistered package"},
		{"web/newpublic/api.go", "", "unregistered package"},
		{"web/feature_test.go", catalog + "/framework", ""},
		{"web/feature_windows.go", catalog + "/framework", "may not import"},
		{"server/next/feature.go", catalog + "/framework", ""},
		{"server/admin/feature.go", catalog + "/framework", "may not import"},
		{"cmd/desktop/d.go", keyring, ""},
		{"cmd/desktop/sub/d.go", "", "unregistered package"},
		{"web/foreign_js_wasm.go", "syscall/js", ""},
		{"web/fake.go", "notstdlib/driver", "may not import"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			source := "package sample"
			if tc.dep != "" {
				source += "\nimport _ " + fmt.Sprintf("%q", tc.dep)
			}
			checkError(t, p.CheckFile(tc.file, []byte(source)), tc.want)
		})
	}
	for _, tc := range []struct {
		pkg, dep string
		std      bool
		want     string
	}{
		{catalog, keyring, false, "forbidden"}, {catalog + "/cmd/desktop", keyring, false, ""},
		{catalog + "/server", keyring, false, "forbidden"}, {catalog + "/web", catalog + "/web/internal/tokens", false, ""},
		{catalog + "/server", "database/sql/driver", true, "forbidden"},
	} {
		checkError(t, p.CheckDependency(tc.pkg, tc.dep, tc.std), tc.want)
	}
}

func TestCrossModulePrivateClosure(t *testing.T) {
	root := t.TempDir()
	const store = keyring + "/store"
	const record = store + "/internal/record"
	for file, source := range map[string]string{
		"go.mod":                               "module " + catalog + "\ngo 1.27\nrequire " + keyring + " v0.0.0\nreplace " + keyring + " => ./drivers",
		"client/client.go":                     "package client\nimport _ \"" + store + "\"",
		"client/internal/cache/cache.go":       "package cache",
		"drivers/go.mod":                       "module " + keyring + "\ngo 1.27",
		"drivers/store/store.go":               "package store\nimport _ \"" + record + "\"",
		"drivers/store/internal/record/row.go": "package record",
	} {
		writeFixture(t, root, file, source)
	}
	client := Access{Allow: []Scope{Exact(store)}}
	p := Policy{
		Independent: true,
		Targets:     []Target{{OS: "linux", Arch: "amd64"}},
		Modules: []Module{
			{Directory: ".", Path: catalog, Packages: []Package{{Directory: Exact("client"), Imports: client, Closure: &client}}},
			{Directory: "drivers", Path: keyring, Packages: []Package{{Directory: Exact("store"), Closure: &Access{}}}},
		},
	}
	checkError(t, Check(t.Context(), root, p, io.Discard), "")
	checkError(t, p.CheckDependency(store, catalog+"/client/internal/cache", false), "links forbidden dependency")
	client.Deny = []Scope{Exact(record)}
	checkError(t, Check(t.Context(), root, p, io.Discard), catalog+"/client links forbidden dependency "+record)
	client.Deny = []Scope{Exact(store)}
	checkError(t, p.CheckDependency(catalog+"/client", record, false), "links forbidden dependency")
}

func TestCatalogInvalidPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		mutate     func(*testing.T, string, *Policy)
	}{
		{"duplicate owner", "conflicting package", func(_ *testing.T, _ string, p *Policy) {
			p.Modules[0].Packages = append(p.Modules[0].Packages, Package{Directory: Exact("web")})
		}},
		{"duplicate module", "conflicting module", func(_ *testing.T, _ string, p *Policy) { p.Modules = append(p.Modules, p.Modules[1]) }},
		{"unknown module", "unregistered module", func(t *testing.T, root string, _ *Policy) {
			writeFixture(t, root, "web/internal/new/go.mod", "module elsewhere.test/nested")
		}},
		{"wrong module identity", "policy expects", func(t *testing.T, root string, _ *Policy) {
			writeFixture(t, root, "drivers/go.mod", "module drivers.test/renamed\ngo 1.27")
		}},
		{"missing declared module", "has no go.mod", func(t *testing.T, root string, _ *Policy) {
			if err := os.Remove(filepath.Join(root, "drivers/go.mod")); err != nil {
				t.Fatal(err)
			}
		}},
		{"stale owner", "stale package declaration", func(_ *testing.T, _ string, p *Policy) {
			p.Modules[0].Packages = append(p.Modules[0].Packages, Package{Directory: Exact("vanished")})
		}},
		{"stale allow", "stale local dependency reference", func(_ *testing.T, _ string, p *Policy) {
			p.Modules[0].Packages[0].TestImports = []Scope{Exact(catalog + "/web/misspelled")}
		}},
		{"dangling platform-only local import", "local import has no source package", func(t *testing.T, root string, _ *Policy) {
			writeFixture(t, root, "web/missing_js_wasm.go", "package web\nimport _ \""+catalog+"/web/internal/missing\"")
		}},
		{"public profile missing", "public package requires an API policy", func(_ *testing.T, _ string, p *Policy) {
			p.Modules[0].RequirePublicAPI = true
		}},
		{"broad allow respects module", "may not import", func(t *testing.T, root string, p *Policy) {
			p.Modules[0].Packages[0].Imports.Allow = []Scope{Subtree(catalog)}
			writeFixture(t, root, "root.go", "package catalog\nimport _ \""+catalog+"/cmd/desktop\"")
		}},
		{"global deny beats test allow", "may not import", func(t *testing.T, root string, p *Policy) {
			p.Modules[0].Packages[0].TestImports = []Scope{Exact("database/sql")}
			writeFixture(t, root, "root_test.go", "package catalog\nimport _ \"database/sql\"")
		}},
		{"global deny beats broad source allow", "may not import", func(t *testing.T, root string, p *Policy) {
			p.Modules[0].Packages[0].Imports.Any = true
			writeFixture(t, root, "root_linux.go", "package catalog\nimport _ \"database/sql/driver\"")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, policy := catalogFixture(t)
			tc.mutate(t, root, &policy)
			checkError(t, Check(t.Context(), root, policy, io.Discard), tc.want)
		})
	}
}

func TestModuleClosureRequirement(t *testing.T) {
	std := &Access{}
	policy := Policy{
		Targets: []Target{{OS: "linux", Arch: "amd64"}},
		Modules: []Module{
			{Directory: ".", Path: catalog, RequirePublicAPI: true, RequireClosure: true,
				Packages: []Package{{Directory: Exact("web"), Closure: std, PublicAPI: std}}},
			{Directory: "tools", Path: catalog + "/tools", Packages: []Package{{Directory: Exact(".")}}},
		},
	}
	checkError(t, policy.validate(), "")
	checkError(t, policy.CheckDependency(catalog+"/web/internal/storage", keyring, false), "links forbidden dependency")
	checkError(t, policy.CheckDependency(catalog+"/tools", keyring, false), "")

	library := &policy.Modules[0]
	registered := library.Packages
	for _, pkg := range []Package{
		{Directory: Exact("newrole"), PublicAPI: std},
		{Directory: Exact("internal/keys")},
		{Directory: Subtree("web/internal/cache")},
	} {
		t.Run(pkg.Directory.Path, func(t *testing.T) {
			library.Packages = append(library.Packages, pkg)
			defer func() { library.Packages = registered }()
			checkError(t, policy.validate(), catalog+"/"+pkg.Directory.Path+": package requires a dependency closure policy")
			library.Packages[len(registered)].Closure = std
			checkError(t, policy.validate(), "")
		})
	}
}

func TestCompiledTargetCoverage(t *testing.T) {
	root := t.TempDir()
	const module = "example.test/coverage"
	for file, source := range map[string]string{
		"go.mod":                         "module " + module + "\ngo 1.27",
		"api/api_linux.go":               "package api\ntype Public string",
		"api/api_test.go":                "package api",
		"api/internal/tagged/js_wasm.go": "//go:build js\n\npackage tagged",
		"ports/usb/port_windows.go":      "package usb",
		"ports/usb/port_test.go":         "package usb",
		"ports/checks/suite_test.go":     "package checks",
		"checks/suite_test.go":           "package checks",
	} {
		writeFixture(t, root, file, source)
	}
	std := &Access{}
	policy := Policy{
		Independent: true,
		Targets:     []Target{{OS: "windows", Arch: "amd64"}, {OS: "linux", Arch: "amd64"}},
		Modules: []Module{{Directory: ".", Path: module, Packages: []Package{
			{Directory: Exact("api"), PublicAPI: std},
			{Directory: Subtree("ports"), Closure: std},
			{Directory: Exact("checks"), PublicAPI: std},
		}}},
	}
	checkError(t, Check(t.Context(), root, policy, io.Discard), "")

	// The public API and each production package in the closure subtree need
	// one actual target. Host-buildable test files alone cannot supply it.
	if err := os.Rename(filepath.Join(root, "api/api_linux.go"), filepath.Join(root, "api/api_linux_arm64.go")); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "ports/mobile/port_linux_arm64.go", "package mobile")
	writeFixture(t, root, "ports/mobile/port_test.go", "package mobile")
	checkError(t, Check(t.Context(), root, policy, io.Discard), "no configured build target covers production sources of "+module+"/api, "+module+"/ports/mobile")

	policy.Targets = append(policy.Targets, Target{OS: "linux", Arch: "arm64"})
	checkError(t, Check(t.Context(), root, policy, io.Discard), "")
}

func TestCompiledCheckSelectsExactPackages(t *testing.T) {
	root := t.TempDir()
	const module = "example.test/exact"
	for file, source := range map[string]string{
		"go.mod":            "module " + module + "\ngo 1.27",
		"root.go":           "package exact\ntype Public string",
		"sibling/broken.go": "package sibling\nvar _ = undefinedIdentifier",
	} {
		writeFixture(t, root, file, source)
	}
	std := &Access{}
	policy := Policy{
		Independent: true,
		Targets:     []Target{{OS: "linux", Arch: "amd64"}},
		Modules: []Module{{Directory: ".", Path: module, Packages: []Package{
			{Directory: Exact("."), Closure: std, PublicAPI: std},
			{Directory: Exact("sibling")},
		}}},
	}
	checkError(t, Check(t.Context(), root, policy, io.Discard), "")

	// Once the selected package actually depends on the broken sibling, compilation must fail.
	policy.Modules[0].Packages[0].Imports = Access{Allow: []Scope{Exact(module + "/sibling")}}
	policy.Modules[0].Packages[0].Closure = &Access{Allow: []Scope{Exact(module + "/sibling")}}
	writeFixture(t, root, "root.go", "package exact\nimport _ \""+module+"/sibling\"\ntype Public string")
	checkError(t, Check(t.Context(), root, policy, io.Discard), "undefinedIdentifier")
}
