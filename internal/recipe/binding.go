package recipe

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"sort"
	"strconv"
	"strings"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/extern"
)

// Match by constructor, not by ordinal. Only the checked Decide export owns
// the policy; these switches convert between two independently versioned ABIs.
func (b binding) adapter(exports codegen.ExportTable) ([]byte, error) {
	decide, err := exports.Function("decide")
	if err != nil {
		return nil, err
	}
	var src strings.Builder
	src.WriteString(header)
	fmt.Fprintf(&src, `package %s

import (
 "context"
 api %q
 owned "github.com/reoring/go4t/controller/ownedconfigmap"
 ctrl "sigs.k8s.io/controller-runtime"
 "sigs.k8s.io/controller-runtime/pkg/client"
)

type Reconciler struct { Client client.Client }

func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
 return binding.SetupWithManager(mgr, r)
}

func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
 return binding.Reconcile(ctx, r.Client, req)
}

var binding = owned.Binding[*api.%[3]s]{
 New: func() *api.%[3]s { return new(api.%[3]s) },
 DataKey: %[4]q,
 Project: func(p *api.%[3]s) (bool, string) { return p.%[5]s, p.%[6]s },
 Decide: choose,
}

func choose(input bool, child owned.Child) owned.Action {
 var observation Child
 switch child {
`, b.pkg, b.path, b.primary, b.key, b.input, b.value)
	for _, v := range exports.Variants["Child"] {
		fmt.Fprintf(&src, "case owned.%s: observation = %s\n", v.Source, v.Name)
	}
	fmt.Fprintf(&src, "default: panic(\"invalid child observation\")\n}\nswitch %s(input, observation) {\n", decide)
	for _, v := range exports.Variants["Action"] {
		fmt.Fprintf(&src, "case %s: return owned.%s\n", v.Name, v.Source)
	}
	src.WriteString("}\npanic(\"invalid generated action\")\n}\n")
	return format.Source([]byte(src.String()))
}

func (b binding) connect(pkg codegen.GeneratedPackage) error {
	adapter, err := b.adapter(pkg.Exports)
	if err != nil {
		return err
	}
	pkg.Sources["reconciler.go"] = adapter
	set := token.NewFileSet()
	var files []*ast.File
	var imports []string
	for name, source := range pkg.Sources {
		if !strings.HasSuffix(name, ".go") {
			continue
		}
		file, err := parser.ParseFile(set, name, source, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		files = append(files, file)
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			imports = append(imports, path)
		}
	}
	sort.Strings(imports)
	var loader extern.Loader
	if err := loader.Preload(imports); err != nil {
		return err
	}
	api, err := loader.Import(b.path)
	if err != nil {
		return err
	}
	if err := b.checkProjection(api); err != nil {
		return err
	}
	// Check the complete package, including client.Object conformance, the
	// pinned runtime ABI, generated exports and every constructor conversion.
	config := types.Config{Importer: &loader}
	_, err = config.Check(b.pkg, set, files, nil)
	return err
}

// Go selectors may implicitly dereference a nil pointer. An optional path
// needs its own missing-value policy and is not a total projection.
func (b binding) checkProjection(api *types.Package) error {
	primary, ok := api.Scope().Lookup(b.primary).(*types.TypeName)
	if !ok {
		return fmt.Errorf("unknown primary type %s.%s", b.path, b.primary)
	}
	check := func(path string, want types.Type) error {
		t := primary.Type()
		for _, part := range strings.Split(path, ".") {
			field, _, indirect := types.LookupFieldOrMethod(t, false, nil, part)
			v, ok := field.(*types.Var)
			if !ok || !v.IsField() || indirect {
				return fmt.Errorf("%s.%s: expected a non-pointer field path to %s", b.primary, path, want)
			}
			t = v.Type()
		}
		if !types.Identical(t, want) {
			return fmt.Errorf("%s.%s: expected %s, got %s", b.primary, path, want, t)
		}
		return nil
	}
	if err := check(b.input, types.Typ[types.Bool]); err != nil {
		return err
	}
	return check(b.value, types.Typ[types.String])
}
