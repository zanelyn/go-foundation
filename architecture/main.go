package architecture

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

var sdkSources = os.DirFS(filepath.Join(build.Default.GOROOT, "src"))

func goList(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "go", append([]string{"list"}, args...)...) // #nosec G204 -- arguments come from the policy and registered Go packages.
	cmd.Dir = dir
	// The last value wins, including over case variants on Windows. A
	// nonempty value also overrides flags persisted by go env -w.
	cmd.Env = append(cmd.Environ(), "GOFLAGS= ")
	return cmd
}

// Check validates the registered modules, source imports, and each configured
// target's compiled graph and public API. It writes coverage to report.
func Check(ctx context.Context, root string, policy Policy, report io.Writer) error {
	if err := policy.validate(); err != nil {
		return err
	}
	packages, err := policy.scan(os.DirFS(root))
	if err != nil {
		return err
	}
	for i := range policy.Modules {
		m := &policy.Modules[i]
		dir := filepath.Join(root, filepath.FromSlash(m.Directory))
		if err := checkModule(ctx, dir, m.Path); err != nil {
			return err
		}
		var selected []string
		uncovered := make(map[string]bool)
		count := 0
		export := false
		for name, p := range packages {
			if p.module != m {
				continue
			}
			count++
			if p.production && (p.owner.Closure != nil || p.checksAPI()) {
				pattern := "."
				if p.dir != "." {
					pattern = "./" + p.dir
				}
				selected = append(selected, pattern)
				export = export || p.checksAPI()
				uncovered[name] = true
			}
		}
		noun := "packages"
		if count == 1 {
			noun = "package"
		}
		if _, err := fmt.Fprintf(report, "%s: checked source in %d %s\n", m.Path, count, noun); err != nil {
			return err
		}
		if len(selected) == 0 {
			continue
		}
		slices.Sort(selected)
		for _, target := range policy.Targets {
			err := policy.checkTarget(ctx, dir, m, packages, selected, target, export, uncovered)
			if err != nil {
				return fmt.Errorf("%s %s/%s: %w", m.Path, target.OS, target.Arch, err)
			}
			if _, err := fmt.Fprintf(report, "%s: checked %s/%s\n", m.Path, target.OS, target.Arch); err != nil {
				return err
			}
		}
		if len(uncovered) > 0 {
			return fmt.Errorf("no configured build target covers production sources of %s", strings.Join(slices.Sorted(maps.Keys(uncovered)), ", "))
		}
	}
	return nil
}

func checkModule(ctx context.Context, dir, expected string) error {
	cmd := goList(ctx, dir, "-mod=readonly", "-m", "-f", "{{.Path}}")
	cmd.Env = append(cmd.Env, "GOWORK=off")
	data, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("read module at %s: %w: %s", dir, err, data)
	}
	if actual := strings.TrimSpace(string(data)); actual != expected {
		return fmt.Errorf("go.mod at %s declares %s, policy expects %s", dir, actual, expected)
	}
	return nil
}

type listedPackage struct {
	ImportPath string
	Standard   bool
	Export     string
	Deps       []string
	GoFiles    []string
}

func (policy Policy) targetEnv(cmd *exec.Cmd, target Target) {
	cmd.Env = append(cmd.Env, "GOOS="+target.OS, "GOARCH="+target.Arch, "CGO_ENABLED=0")
	if policy.Independent {
		cmd.Env = append(cmd.Env, "GOWORK=off")
	}
}

func noBuildableProductionFiles(errText string, goFiles, ignoredGoFiles int) bool {
	return goFiles == 0 && ignoredGoFiles > 0 && strings.HasPrefix(errText, "build constraints exclude all Go files in ")
}

func batchPatterns(patterns []string, limit int) [][]string {
	var batches [][]string
	for len(patterns) > 0 {
		size := 0
		count := 0
		for count < len(patterns) {
			size += len(patterns[count]) + 3
			if size > limit && count > 0 {
				break
			}
			count++
		}
		batches = append(batches, patterns[:count])
		patterns = patterns[count:]
	}
	return batches
}

func (policy Policy) buildablePatterns(ctx context.Context, dir string, sources inventory, selected []string, target Target) ([]string, error) {
	const maxPatternBytes = 16 << 10
	base := []string{"-e", "-find", "-mod=readonly", "-json=Dir,ImportPath,GoFiles,IgnoredGoFiles,TestGoFiles,XTestGoFiles,Error"}
	type probedPackage struct {
		Dir            string
		ImportPath     string
		GoFiles        []string
		IgnoredGoFiles []string
		TestGoFiles    []string
		XTestGoFiles   []string
		Error          *struct {
			Err string
		}
	}
	var patterns []string
	for _, batch := range batchPatterns(selected, maxPatternBytes) {
		cmd := goList(ctx, dir, append(slices.Clone(base), batch...)...)
		policy.targetEnv(cmd, target)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list: %w: %s", err, stderr.String())
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		for {
			var p probedPackage
			err := decoder.Decode(&p)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, err
			}
			if p.Error != nil {
				if noBuildableProductionFiles(p.Error.Err, len(p.GoFiles), len(p.IgnoredGoFiles)) {
					continue
				}
				label := p.ImportPath
				if label == "" {
					label = p.Dir
				}
				return nil, fmt.Errorf("go list %s: %s", label, p.Error.Err)
			}
			if len(p.GoFiles) == 0 {
				continue
			}
			pattern := p.ImportPath
			if src, ok := sources[p.ImportPath]; ok {
				if src.dir == "." {
					pattern = "."
				} else {
					pattern = "./" + src.dir
				}
			}
			patterns = append(patterns, pattern)
		}
	}
	return patterns, nil
}

func (policy Policy) checkTarget(ctx context.Context, dir string, m *Module, sources inventory, selected []string, target Target, export bool, uncovered map[string]bool) error {
	buildable, err := policy.buildablePatterns(ctx, dir, sources, selected, target)
	if err != nil || len(buildable) == 0 {
		return err
	}
	const maxPatternBytes = 16 << 10
	base := []string{"-deps", "-mod=readonly", "-json=ImportPath,Standard,Export,Deps,GoFiles"}
	if export {
		base = append(base, "-export")
	}
	for _, batch := range batchPatterns(buildable, maxPatternBytes) {
		if err := policy.checkTargetBatch(ctx, dir, m, sources, base, batch, target, uncovered); err != nil {
			return err
		}
	}
	return nil
}

func (policy Policy) checkTargetBatch(ctx context.Context, dir string, m *Module, sources inventory, base, batch []string, target Target, uncovered map[string]bool) error {
	cmd := goList(ctx, dir, append(slices.Clone(base), batch...)...)
	policy.targetEnv(cmd, target)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("go list: %w: %s", err, stderr.String())
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	packages := make(map[string]listedPackage)
	for {
		var p listedPackage
		err := decoder.Decode(&p)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		packages[p.ImportPath] = p
	}
	reader := exportReader(packages)
	for _, name := range slices.Sorted(maps.Keys(packages)) {
		p, local := sources[name]
		if !local || p.module != m || len(packages[name].GoFiles) == 0 {
			continue
		}
		if p.owner.Closure != nil {
			for _, dep := range packages[name].Deps {
				if err := policy.CheckDependency(name, dep, packages[dep].Standard); err != nil {
					return err
				}
			}
		}
		if p.checksAPI() {
			a := p.owner.PublicAPI
			allowed := func(dep string) bool {
				return !private(dep) && !matches(policy.Deny, dep) && !matches(m.Deny, dep) &&
					!matches(a.Deny, dep) && (dep == name || policy.permits(*a, dep, packages[dep].Standard))
			}
			if err := checkAPI(reader, name, allowed); err != nil {
				return err
			}
		}
		delete(uncovered, name)
	}
	return nil
}

// CheckDependency checks an edge from a production package to one member of
// its compiled dependency closure (with the Go toolchain's Standard flag).
func (policy Policy) CheckDependency(pkg, dep string, standard bool) error {
	m := policy.moduleFor(pkg)
	if m == nil {
		return fmt.Errorf("unregistered module for %s", pkg)
	}
	owner := m.owner(relative(pkg, m.Path))
	if owner == nil {
		return fmt.Errorf("unregistered package %s", pkg)
	}
	a := owner.Closure
	if a == nil {
		return nil
	}
	denied := func(name string) bool {
		return matches(policy.Deny, name) || matches(m.Deny, name) || matches(a.Deny, name)
	}
	if !denied(dep) {
		if policy.permits(*a, dep, standard) {
			return nil
		}
		// Approved local components may grow private implementations without
		// making those implementations independent public dependencies.
		if target := policy.moduleFor(dep); target != nil {
			targetOwner := target.owner(relative(dep, target.Path))
			if targetOwner != nil && target.privateDependency(targetOwner, dep) {
				ownerPath := path.Join(target.Path, targetOwner.Directory.Path)
				if !denied(ownerPath) && (target == m && targetOwner == owner || policy.allows(a.Allow, ownerPath)) {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("%s links forbidden dependency %s", pkg, dep)
}
