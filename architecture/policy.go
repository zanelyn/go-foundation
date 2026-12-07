// Package architecture checks a repository against its declared Go module and package boundaries.
package architecture

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// Scope selects exactly one path, or a tree on slash-separated path boundaries.
type Scope struct {
	Path string
	Tree bool
}

// Exact selects a single package or module-relative directory.
func Exact(name string) Scope { return Scope{Path: name} }

// Subtree selects a path and its slash-separated descendants.
func Subtree(name string) Scope { return Scope{Path: name, Tree: true} }

func under(name, root string) bool {
	return name == root || root == "." || strings.HasPrefix(name, root+"/")
}

func (s Scope) matches(name string) bool {
	return s.Path == name || s.Tree && under(name, s.Path)
}

// Access permits standard packages and imports matching Allow. A zero Access
// permits only the standard library. Deny takes precedence, including over Any.
// Paths in Allow and Deny are full Go import paths; subtree Allow scopes stop
// at registered module boundaries.
type Access struct {
	Any         bool
	Allow, Deny []Scope
}

func matches(scopes []Scope, name string) bool {
	return slices.ContainsFunc(scopes, func(s Scope) bool { return s.matches(name) })
}

func (policy Policy) allows(scopes []Scope, name string) bool {
	module := policy.moduleFor(name)
	return slices.ContainsFunc(scopes, func(s Scope) bool {
		return s.matches(name) && policy.moduleFor(s.Path) == module
	})
}

func (policy Policy) permits(a Access, name string, standard bool) bool {
	return a.Any || standard || policy.allows(a.Allow, name)
}

// Package declares ownership within a module. A registered non-root package also
// owns its internal/ tree unless a more specific declaration takes responsibility.
type Package struct {
	Directory   Scope
	Imports     Access
	TestImports []Scope
	// Closure checks compiled dependencies when non-nil; nil skips closure checks.
	Closure *Access
	// PublicAPI checks the origins of types in exported declarations when non-nil;
	// nil skips public API checks.
	PublicAPI *Access
}

// Module binds a repository directory to the expected go.mod identity.
// Deny applies to source imports, compiled dependencies and public signatures.
type Module struct {
	// RequireClosure makes a compiled dependency policy mandatory for every package declaration.
	RequireClosure bool
	// RequirePublicAPI makes an exported-type profile mandatory for every public package in the module.
	RequirePublicAPI bool
	Directory, Path  string
	Deny             []Scope
	Packages         []Package
}

// Target is a CGO-disabled Go build target.
type Target struct {
	OS, Arch string
}

// Policy declares all repository modules. Independent disables go.work when
// checking compiled targets, for repositories that build standalone modules.
type Policy struct {
	Deny        []Scope
	Modules     []Module
	Targets     []Target
	Independent bool
}

func (m Module) owner(dir string) *Package {
	var best *Package
	for i := range m.Packages {
		p := &m.Packages[i]
		if !p.Directory.matches(dir) && (p.Directory.Path == "." || !under(dir, path.Join(p.Directory.Path, "internal"))) {
			continue
		}
		if best == nil || best.Directory.Path == "." && p.Directory.Path != "." || len(best.Directory.Path) < len(p.Directory.Path) ||
			(best.Directory.Path == p.Directory.Path && !p.Directory.Tree) {
			best = p
		}
	}
	return best
}

func (policy Policy) moduleFor(name string) *Module {
	var best *Module
	for i := range policy.Modules {
		m := &policy.Modules[i]
		if under(name, m.Path) && (best == nil || len(best.Path) < len(m.Path)) {
			best = m
		}
	}
	return best
}

func relative(name, root string) string {
	if name == root {
		return "."
	}
	if root == "." {
		return name
	}
	return strings.TrimPrefix(name, root+"/")
}

func (m Module) privateDependency(owner *Package, dep string) bool {
	return owner.Directory.Path != "." && under(dep, path.Join(m.Path, owner.Directory.Path, "internal")) && m.owner(relative(dep, m.Path)) == owner
}

func private(name string) bool {
	return slices.Contains(strings.Split(name, "/"), "internal")
}

// Go internal visibility is checked even for tagged or test sources that
// were never compiled. Apply every internal boundary in nested trees.
func visible(importer, dep string) bool {
	parts := strings.Split(dep, "/")
	for i, part := range parts {
		if part == "internal" {
			parent := strings.Join(parts[:i], "/")
			if parent == "" || !under(importer, parent) {
				return false
			}
		}
	}
	return true
}

func validPath(s string) bool {
	return fs.ValidPath(s) && !strings.ContainsAny(s, "\\* \t\r\n") &&
		!strings.Contains(s, "...")
}

func (p Package) allowScopes() []Scope {
	scopes := slices.Clone(p.TestImports)
	for _, a := range []*Access{&p.Imports, p.Closure, p.PublicAPI} {
		if a != nil {
			scopes = append(scopes, a.Allow...)
		}
	}
	return scopes
}

func (p Package) denyScopes() []Scope {
	var scopes []Scope
	for _, a := range []*Access{&p.Imports, p.Closure, p.PublicAPI} {
		if a != nil {
			scopes = append(scopes, a.Deny...)
		}
	}
	return scopes
}

func (p Package) scopes() []Scope {
	return append(p.allowScopes(), p.denyScopes()...)
}

func (policy Policy) validate() error {
	modules, dirs := map[string]bool{}, map[string]bool{}
	for _, m := range policy.Modules {
		if !validPath(m.Directory) || !validPath(m.Path) || m.Path == "." || dirs[m.Directory] || modules[m.Path] {
			return fmt.Errorf("invalid or conflicting module %q at %q", m.Path, m.Directory)
		}
		modules[m.Path], dirs[m.Directory] = true, true
		declared := make(map[Scope]bool)
		scopes := append(slices.Clone(policy.Deny), m.Deny...)
		for _, pkg := range m.Packages {
			d := pkg.Directory
			if !validPath(d.Path) || declared[d] {
				return fmt.Errorf("%s: invalid or conflicting package declaration %+v", m.Path, d)
			}
			// Public libraries require explicit package registration; a tree at
			// the module root could silently take ownership of new public APIs.
			if pkg.PublicAPI != nil && (d.Tree || private(d.Path)) {
				return fmt.Errorf("%s/%s: public API requires an exact public package", m.Path, d.Path)
			}
			if m.RequirePublicAPI && !private(d.Path) && pkg.PublicAPI == nil {
				return fmt.Errorf("%s/%s: public package requires an API policy", m.Path, d.Path)
			}
			if m.RequireClosure && pkg.Closure == nil {
				return fmt.Errorf("%s/%s: package requires a dependency closure policy", m.Path, d.Path)
			}
			declared[d] = true
			scopes = append(scopes, pkg.scopes()...)
		}
		for _, s := range scopes {
			if !validPath(s.Path) || s.Path == "." {
				return fmt.Errorf("%s: invalid import scope %q", m.Path, s.Path)
			}
		}
	}
	if !dirs["."] {
		return fmt.Errorf("missing root module declaration")
	}
	targets := map[Target]bool{}
	for _, target := range policy.Targets {
		if target.OS == "" || target.Arch == "" || targets[target] {
			return fmt.Errorf("invalid or duplicate target %+v", target)
		}
		targets[target] = true
	}
	if len(targets) == 0 {
		for _, m := range policy.Modules {
			for _, p := range m.Packages {
				if p.Closure != nil || p.PublicAPI != nil {
					return fmt.Errorf("%s: compiled policy needs at least one target", m.Path)
				}
			}
		}
	}
	return nil
}
