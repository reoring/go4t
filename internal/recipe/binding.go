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

const ownedImport = `owned "github.com/reoring/go4t/controller/ownedconfigmap"`

// All profiles expose the same controller-runtime surface.
func reconciler(pkg, imports string) *strings.Builder {
	var src strings.Builder
	src.WriteString(header)
	fmt.Fprintf(&src, `package %s

import (
 "context"
 %s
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

`, pkg, imports)
	return &src
}

func (b binding) adapter(exports codegen.ExportTable) ([]byte, error) {
	decide, err := exports.Function("decide")
	if err != nil {
		return nil, err
	}
	src := reconciler(b.pkg, fmt.Sprintf("api %q\n %s", b.path, ownedImport))
	fmt.Fprintf(src, `var binding = owned.Binding[*api.%[1]s]{
 New: func() *api.%[1]s { return new(api.%[1]s) },
 DataKey: %[2]q,
 Project: func(p *api.%[1]s) (bool, string) { return p.%[3]s, p.%[4]s },
 Decide: choose,
}
`, b.primary, b.key, b.input, b.value)
	writeChoose(src, exports, decide)
	return format.Source([]byte(src.String()))
}

// Match by constructor, not by ordinal. Only the checked Decide export owns
// the policy; these switches convert between two independently versioned ABIs.
func writeChoose(src *strings.Builder, exports codegen.ExportTable, decide string) {
	src.WriteString(`
func choose(input bool, child owned.Child) owned.Action {
 var observation Child
 switch child {
`)
	for _, v := range exports.Variants["Child"] {
		fmt.Fprintf(src, "case owned.%s: observation = %s\n", v.Source, v.Name)
	}
	fmt.Fprintf(src, "default: panic(\"invalid child observation\")\n}\nswitch %s(input, observation) {\n", decide)
	for _, v := range exports.Variants["Action"] {
		fmt.Fprintf(src, "case %s: return owned.%s\n", v.Name, v.Source)
	}
	src.WriteString("}\npanic(\"invalid generated action\")\n}\n")
}

func (b binding) connect(pkg codegen.GeneratedPackage) error {
	return connectGo(pkg, b.pkg, b)
}

type goBinding interface {
	adapter(codegen.ExportTable) ([]byte, error)
	checkAPI(types.Importer) error
}

func connectGo(pkg codegen.GeneratedPackage, name string, b goBinding) error {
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
	if err := b.checkAPI(&loader); err != nil {
		return err
	}
	// Check the complete package, including client.Object conformance, the
	// pinned runtime ABI, generated exports and every constructor conversion.
	config := types.Config{Importer: &loader}
	_, err = config.Check(name, set, files, nil)
	return err
}

func (b binding) checkAPI(loader types.Importer) error {
	api, err := loader.Import(b.path)
	if err != nil {
		return err
	}
	return b.checkProjection(api)
}

func (b binding) checkProjection(api *types.Package) error {
	primary, err := apiType(api, b.primary, "primary")
	if err != nil {
		return err
	}
	if err := checkField(primary, b.input, types.Typ[types.Bool]); err != nil {
		return err
	}
	return checkField(primary, b.value, types.Typ[types.String])
}

func apiType(api *types.Package, name, role string) (*types.TypeName, error) {
	obj, ok := api.Scope().Lookup(name).(*types.TypeName)
	if !ok {
		return nil, fmt.Errorf("unknown %s type %s.%s", role, api.Path(), name)
	}
	return obj, nil
}

// Go selectors may implicitly dereference a nil pointer, including through
// promoted fields. An optional path needs its own missing-value policy.
func checkField(root *types.TypeName, path string, want ...types.Type) error {
	return checkPath(root, path, nil, want...)
}

func checkPath(root *types.TypeName, path string, validate func(types.Type, []int) error, want ...types.Type) error {
	t := root.Type()
	for _, part := range strings.Split(path, ".") {
		field, index, indirect := types.LookupFieldOrMethod(t, false, nil, part)
		v, ok := field.(*types.Var)
		if !ok || !v.IsField() || indirect {
			return fmt.Errorf("%s.%s: expected a non-pointer field path to %s", root.Name(), path, want[0])
		}
		if validate != nil {
			if err := validate(t, index); err != nil {
				return fmt.Errorf("%s.%s: %w", root.Name(), path, err)
			}
		}
		t = v.Type()
	}
	for _, target := range want {
		if types.Identical(t, target) {
			return nil
		}
	}
	names := make([]string, len(want))
	for i, target := range want {
		names[i] = target.String()
	}
	return fmt.Errorf("%s.%s: expected %s, got %s", root.Name(), path, strings.Join(names, " or "), t)
}
