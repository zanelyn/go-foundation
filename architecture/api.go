package architecture

import (
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"slices"
)

func exportReader(packages map[string]listedPackage) types.Importer {
	lookup := func(name string) (io.ReadCloser, error) {
		p, ok := packages[name]
		if !ok || p.Export == "" {
			return nil, fmt.Errorf("go list returned no export data for %s", name)
		}
		return os.Open(p.Export) // #nosec G304 -- go list supplies the compiler's export file.
	}
	return importer.ForCompiler(token.NewFileSet(), "gc", lookup)
}

func checkAPI(reader types.Importer, name string, allowed func(string) bool) error {
	pkg, err := reader.Import(name)
	if err != nil {
		return err
	}
	for _, symbol := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(symbol)
		if obj.Exported() {
			audit := publicTypes{owner: name, allowed: allowed, seen: make(map[types.Type]bool)}
			if err := audit.visit(obj.Type()); err != nil {
				return fmt.Errorf("%s.%s: %w", name, symbol, err)
			}
		}
	}
	return nil
}

type publicTypes struct {
	owner   string
	allowed func(string) bool
	seen    map[types.Type]bool
}

func (a publicTypes) named(obj *types.TypeName) error {
	if pkg := obj.Pkg(); pkg != nil && (!obj.Exported() || !a.allowed(pkg.Path())) {
		return fmt.Errorf("public signature exposes %s", obj)
	}
	return nil
}

func (a publicTypes) visit(t types.Type) error {
	if t == nil || a.seen[t] {
		return nil
	}
	a.seen[t] = true
	var children []types.Type
	switch x := t.(type) {
	case *types.Basic:
		if x.Kind() == types.UnsafePointer && !a.allowed("unsafe") {
			return fmt.Errorf("public signature exposes unsafe.Pointer")
		}
	case *types.Alias:
		if err := a.named(x.Obj()); err != nil {
			return err
		}
		children = append(children, x.Rhs())
		children = slices.AppendSeq(children, x.TypeArgs().Types())
		children = appendParams(children, x.TypeParams())
	case *types.Named:
		if err := a.named(x.Obj()); err != nil {
			return err
		}
		children = slices.AppendSeq(children, x.TypeArgs().Types())
		if p := x.Obj().Pkg(); p != nil && p.Path() == a.owner {
			if s, ok := x.Underlying().(*types.Struct); ok {
				children = appendFields(children, x, s)
			} else {
				children = append(children, x.Underlying())
			}
			children = appendParams(children, x.TypeParams())
			children = appendMethods(children, x)
		}
	case *types.Pointer:
		children = append(children, x.Elem())
	case *types.Array:
		children = append(children, x.Elem())
	case *types.Slice:
		children = append(children, x.Elem())
	case *types.Chan:
		children = append(children, x.Elem())
	case *types.Map:
		children = append(children, x.Key(), x.Elem())
	case *types.Struct:
		children = appendFields(children, x, x)
		children = appendMethods(children, x)
	case *types.Signature:
		children = append(children, x.Params(), x.Results())
		children = appendParams(children, x.TypeParams())
	case *types.Tuple:
		for i := 0; i < x.Len(); i++ {
			children = append(children, x.At(i).Type())
		}
	case *types.Interface:
		for i := 0; i < x.NumMethods(); i++ {
			children = append(children, x.Method(i).Type())
		}
		for i := 0; i < x.NumEmbeddeds(); i++ {
			children = append(children, x.EmbeddedType(i))
		}
	case *types.TypeParam:
		children = append(children, x.Constraint())
	case *types.Union:
		for i := 0; i < x.Len(); i++ {
			children = append(children, x.Term(i).Type())
		}
	default:
		return fmt.Errorf("unknown public Go type %T", t)
	}
	for _, child := range children {
		if err := a.visit(child); err != nil {
			return err
		}
	}
	return nil
}

func appendMethods(children []types.Type, receiver types.Type) []types.Type {
	for method := range types.NewMethodSet(types.NewPointer(receiver)).Methods() {
		if method.Obj().Exported() {
			children = append(children, method.Type())
		}
	}
	return children
}

// Private embedded fields can promote public fields. Resolve their selectors on
// the original type so ambiguous or shadowed fields stay out of its public API.
func appendFields(children []types.Type, receiver types.Type, outer *types.Struct) []types.Type {
	seen := make(map[*types.Struct]bool)
	var walk func(*types.Struct)
	walk = func(s *types.Struct) {
		if seen[s] {
			return
		}
		seen[s] = true
		for f := range s.Fields() {
			if f.Exported() {
				sel, ok := types.LookupSelection(receiver, true, nil, f.Name())
				if ok && sel.Kind() == types.FieldVal && sel.Obj() == f {
					children = append(children, sel.Type())
				}
			}
			if f.Embedded() {
				t := types.Unalias(f.Type())
				if p, ok := t.(*types.Pointer); ok {
					t = p.Elem()
				}
				if embedded, ok := t.Underlying().(*types.Struct); ok {
					walk(embedded)
				}
			}
		}
	}
	walk(outer)
	return children
}

func appendParams(typesList []types.Type, params *types.TypeParamList) []types.Type {
	for i := 0; i < params.Len(); i++ {
		typesList = append(typesList, params.At(i))
	}
	return typesList
}
