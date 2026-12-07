package architecture

import (
	"errors"
	"fmt"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type sourcePackage struct {
	module     *Module
	owner      *Package
	dir        string // module-relative
	production bool   // contains at least one non-test source file across build configurations
}

func (p sourcePackage) checksAPI() bool {
	return p.owner.PublicAPI != nil && p.dir == p.owner.Directory.Path
}

type inventory map[string]sourcePackage

type localImport struct {
	file          string
	importer      string
	dependency    string
	testedPackage string
}

type sourceReferences struct {
	imports       []localImport
	internalTests map[testPackage]bool
}

type testPackage struct {
	path string
	name string
}

func (policy Policy) source(file string) (sourcePackage, error) {
	dir := path.Dir(file)
	var m *Module
	for i := range policy.Modules {
		candidate := &policy.Modules[i]
		if under(dir, candidate.Directory) && (m == nil || m.Directory == "." || len(candidate.Directory) > len(m.Directory)) {
			m = candidate
		}
	}
	if m == nil {
		return sourcePackage{}, fmt.Errorf("%s: unregistered module", file)
	}
	dir = relative(dir, m.Directory)
	owner := m.owner(dir)
	if owner == nil {
		return sourcePackage{}, fmt.Errorf("%s: unregistered package %q in %s", file, dir, m.Path)
	}
	return sourcePackage{module: m, owner: owner, dir: dir}, nil
}

func standardPackage(dep string) bool {
	first, _, _ := strings.Cut(dep, "/")
	if strings.Contains(first, ".") || first == "cmd" || !validPath(dep) || dep != strings.ToLower(dep) {
		return false
	}
	for _, part := range strings.Split(dep, "/") {
		if strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") || part == "vendor" || part == "testdata" {
			return false
		}
	}
	// FindOnly ignores the host's file selection. syscall/js is a standard
	// package even when scanning js/wasm sources on another host.
	p, err := build.Default.Import(dep, "", build.FindOnly)
	if err != nil || !p.Goroot {
		return false
	}
	entries, err := fs.ReadDir(sdkSources, dep)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		return !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") &&
			!strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(e.Name(), "_")
	})
}

func (policy Policy) checkFile(file string, data []byte, p sourcePackage, standard map[string]bool, refs *sourceReferences) error {
	positions := token.NewFileSet()
	f, err := parser.ParseFile(positions, file, data, parser.ImportsOnly|parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	name := path.Join(p.module.Path, p.dir)
	test := strings.HasSuffix(file, "_test.go")
	var testedPackage string
	if test && refs != nil {
		if pkg, external := strings.CutSuffix(f.Name.Name, "_test"); external {
			testedPackage = pkg
		} else {
			refs.internalTests[testPackage{path: name, name: pkg}] = true
		}
	}
	var problems []error
	for _, imp := range f.Imports {
		dep, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return err
		}
		std, known := standard[dep]
		if !known {
			std = standardPackage(dep)
			standard[dep] = std
		}
		local := policy.moduleFor(dep)
		registered := local == nil || local.owner(relative(dep, local.Path)) != nil
		if local != nil && refs != nil {
			refs.imports = append(refs.imports, localImport{file: file, importer: name, dependency: dep, testedPackage: testedPackage})
		}
		privateDep := local == p.module && p.module.privateDependency(p.owner, dep)
		if registered && visible(name, dep) && !matches(policy.Deny, dep) && !matches(p.module.Deny, dep) && !matches(p.owner.Imports.Deny, dep) &&
			(policy.permits(p.owner.Imports, dep, std) || privateDep || test && (name == dep || policy.allows(p.owner.TestImports, dep))) {
			continue
		}
		problems = append(problems, fmt.Errorf("%s: %s may not import %s", positions.PositionFor(imp.Pos(), false), name, dep))
	}
	return errors.Join(problems...)
}

// CheckFile checks the physical repository-relative source path against the
// same direct-import rules as Check. Use Check for full inventory validation.
func (policy Policy) CheckFile(file string, data []byte) error {
	file = filepath.ToSlash(file)
	p, err := policy.source(file)
	if err != nil {
		return err
	}
	return policy.checkFile(file, data, p, make(map[string]bool), nil)
}

func (policy Policy) scan(tree fs.FS) (inventory, error) {
	packages := make(inventory)
	refs := sourceReferences{internalTests: make(map[testPackage]bool)}
	standard := make(map[string]bool)
	modules := make(map[string]bool)
	for _, m := range policy.Modules {
		modules[m.Directory] = false
	}
	var problems []error
	err := fs.WalkDir(tree, ".", func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		ignored := strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
		if d.IsDir() {
			if file != "." && (ignored || name == "vendor" || name == "node_modules" || name == "testdata") {
				return fs.SkipDir
			}
			marker := path.Join(file, "go.mod")
			info, err := fs.Stat(tree, marker)
			switch {
			case err == nil && !info.IsDir():
				if _, ok := modules[file]; !ok {
					problems = append(problems, fmt.Errorf("%s: unregistered module", marker))
					return fs.SkipDir
				}
				modules[file] = true
			case err != nil && !errors.Is(err, fs.ErrNotExist):
				problems = append(problems, fmt.Errorf("%s: %w", marker, err))
			}
			return nil
		}
		if ignored || !strings.HasSuffix(name, ".go") {
			return nil
		}
		p, err := policy.source(file)
		if err != nil {
			problems = append(problems, err)
			return nil
		}
		pkg := path.Join(p.module.Path, p.dir)
		if policy.moduleFor(pkg) != p.module {
			return fmt.Errorf("%s: conflicting modules for import path %s", file, pkg)
		}
		p.production = !strings.HasSuffix(name, "_test.go") || packages[pkg].production
		packages[pkg] = p
		data, err := fs.ReadFile(tree, file)
		if err != nil {
			return err
		}
		if err := policy.checkFile(file, data, p, standard, &refs); err != nil {
			problems = append(problems, err)
		}
		return nil
	})
	for _, ref := range refs.imports {
		p, ok := packages[ref.dependency]
		testsOwnPackage := ref.importer == ref.dependency && refs.internalTests[testPackage{path: ref.dependency, name: ref.testedPackage}]
		if !ok {
			problems = append(problems, fmt.Errorf("%s: local import has no source package %s", ref.file, ref.dependency))
		} else if !p.production && !testsOwnPackage {
			problems = append(problems, fmt.Errorf("%s: local import has no production source package %s", ref.file, ref.dependency))
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(modules)) {
		if !modules[dir] {
			problems = append(problems, fmt.Errorf("%s: registered module has no go.mod", dir))
		}
	}
	return packages, errors.Join(append(problems, err, policy.checkReferences(packages))...)
}

func (policy Policy) checkReferences(packages inventory) error {
	used := make(map[*Package]bool)
	for _, p := range packages {
		used[p.owner] = true
	}
	var problems []error
	for _, m := range policy.Modules {
		denyRefs := append(slices.Clone(policy.Deny), m.Deny...)
		var allowRefs []Scope
		for i := range m.Packages {
			p := &m.Packages[i]
			if !used[p] || !p.Directory.Tree && packages[path.Join(m.Path, p.Directory.Path)].owner != p {
				problems = append(problems, fmt.Errorf("%s: stale package declaration %s", m.Path, p.Directory.Path))
			}
			allowRefs = append(allowRefs, p.allowScopes()...)
			denyRefs = append(denyRefs, p.denyScopes()...)
		}
		for _, ref := range allowRefs {
			refModule := policy.moduleFor(ref.Path)
			if refModule == nil {
				continue
			}
			found := false
			for name := range packages {
				if ref.matches(name) && policy.moduleFor(name) == refModule {
					found = true
					break
				}
			}
			if !found {
				problems = append(problems, fmt.Errorf("%s: stale local dependency reference %s", m.Path, ref.Path))
			}
		}
		for _, ref := range denyRefs {
			if policy.moduleFor(ref.Path) == nil {
				continue
			}
			found := false
			for name := range packages {
				if ref.matches(name) {
					found = true
					break
				}
			}
			if !found {
				problems = append(problems, fmt.Errorf("%s: stale local dependency reference %s", m.Path, ref.Path))
			}
		}
	}
	return errors.Join(problems...)
}
