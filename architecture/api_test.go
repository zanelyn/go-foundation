package architecture

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

func TestPublicTypes(t *testing.T) {
	const source = `package web
type private int
type Public int
type Value[T any] struct{}
type Alias[T any] = int
type PublicAlias = Public
type BadAlias = Alias[private]
type BadNamed = Value[private]
type BadConstraint[T interface{ private | string }] struct{}
type BadCallback func([]map[string]chan<- *private)
type BadInterface interface{ Read() private }
type BadField struct{ X [2]private }
type embedded struct{ X private }
type other struct{ X private }
type Promoted struct{ *embedded }
type Shadowed struct{ embedded; X Public }
type Ambiguous struct{ embedded; other }
type privateFields struct{ x private }
type Opaque struct{ privateFields; hidden private }
type recursive struct{ *recursive }
type Recursive struct{ recursive }
type methodOnly struct{}
func (*methodOnly) Read() private { return 0 }
type PromotedMethod struct{ methodOnly }
var Anonymous struct{ methodOnly }
type Generic[T any] struct{ X T }
type hiddenGeneric[T any] struct{ X T }
type PromotedGeneric struct{ hiddenGeneric[private] }
type SafeGeneric struct{ hiddenGeneric[int] }
type MethodShadow struct{ embedded }
func (MethodShadow) X() string { return "" }
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "web.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg := types.Config{}
	pkg, err := cfg.Check("example.test/catalog/web", fset, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		want string
	}{
		{"PublicAlias", ""}, {"SafeGeneric", ""}, {"Generic", ""}, {"Opaque", ""},
		{"Recursive", ""}, {"Shadowed", ""}, {"Ambiguous", ""}, {"MethodShadow", ""},
		{"BadAlias", "private"}, {"BadNamed", "private"}, {"BadConstraint", "private"},
		{"BadCallback", "private"}, {"BadInterface", "private"}, {"BadField", "private"},
		{"Promoted", "private"}, {"PromotedMethod", "private"}, {"Anonymous", "private"},
		{"PromotedGeneric", "private"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			audit := publicTypes{owner: pkg.Path(), allowed: func(string) bool { return true }, seen: make(map[types.Type]bool)}
			checkError(t, audit.visit(pkg.Scope().Lookup(tc.name).Type()), tc.want)
		})
	}
}

func TestPublicUnsafePointer(t *testing.T) {
	const source = `package web
import "unsafe"
type Raw struct{ Addr unsafe.Pointer }
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "web.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg := types.Config{Importer: importer.Default()}
	pkg, err := cfg.Check("example.test/catalog/web", fset, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := pkg.Scope().Lookup("Raw").Type()
	denied := publicTypes{owner: pkg.Path(), allowed: func(p string) bool { return p != "unsafe" }, seen: make(map[types.Type]bool)}
	checkError(t, denied.visit(raw), "unsafe.Pointer")
	allowed := publicTypes{owner: pkg.Path(), allowed: func(string) bool { return true }, seen: make(map[types.Type]bool)}
	checkError(t, allowed.visit(raw), "")
}
