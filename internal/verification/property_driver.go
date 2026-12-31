package verification

import (
	"errors"
	"fmt"
	goast "go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
)

// ExportTable describes fields and constructors, but not the parameter types
// of a wrapper. Read those from the compiler's own declarations so imported
// and instantiated records need no second mirror naming scheme.
func propertyParameters(pkg codegen.GeneratedPackage, plan propertyPlan, related []string) ([]string, error) {
	const filename = "go4t_export.go"
	src := pkg.Sources[filename]
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, filename, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	mirrors := func(name string) ([]string, error) {
		wrapper := pkg.Exports.Functions[name]
		for _, decl := range file.Decls {
			fn, ok := decl.(*goast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name != wrapper || !token.IsExported(wrapper) {
				continue
			}
			f := set.File(fn.Pos())
			var params []string
			for _, p := range fn.Type.Params.List {
				typ := string(src[f.Offset(p.Type.Pos()):f.Offset(p.Type.End())])
				for range p.Names {
					params = append(params, typ)
				}
			}
			return params, nil
		}
		return nil, fmt.Errorf("unsupported property input: no typed Go mirror for %q", name)
	}
	params, err := mirrors(plan.name)
	if err != nil {
		return nil, err
	}
	if len(params) != len(plan.predicate.Decl.Params) {
		return nil, errors.New("incomplete property parameter mirrors")
	}
	if plan.guard != "" {
		related = append(related, plan.guard)
	}
	for _, name := range related {
		other, err := mirrors(name)
		if err != nil {
			return nil, err
		}
		if !slices.Equal(other, params) {
			role := "predicate or metric"
			if name == plan.guard {
				role = "precondition"
			}
			return nil, fmt.Errorf("%s %q must have the same parameters as %q", role, name, plan.name)
		}
	}
	return params, nil
}

// All checks operate on a single typed tuple, with one generator, replay
// codec and shrinking strategy regardless of the number of observations.
func propertyPrelude(pkg codegen.GeneratedPackage, plan propertyPlan, related []string, imports string) (*propertyGenerator, string, error) {
	params, err := propertyParameters(pkg, plan, related)
	if err != nil {
		return nil, "", err
	}
	g := &propertyGenerator{exports: pkg.Exports, domains: make(map[string]propertyShape)}
	g.WriteString(driver.Head + imports + propertySupport)
	fields := make([]propertyField, len(params))
	args := make([]string, len(params))
	for i, typ := range params {
		name := "A" + strconv.Itoa(i)
		site := plan.predicate.Decl.Params[i].DisplayName()
		if site == "_" || site == "" {
			site = name
		}
		shape, err := g.domain(typ)
		if err != nil {
			return nil, "", fmt.Errorf("unsupported property input %s (%s): %w", site, types.TypeString(plan.predicate.Scheme.Type.Params[i]), err)
		}
		fields[i] = propertyField{name: name, site: site, propertyShape: shape}
		args[i] = "x." + name
	}
	g.WriteString("type input struct {\n")
	for _, f := range fields {
		fmt.Fprintf(g, "%s %s\n", f.name, f.typ)
	}
	g.WriteString("}\n")
	if _, err := g.product("inputs", "input", fields); err != nil {
		return nil, "", err
	}
	return g, strings.Join(args, ","), nil
}

func propertyDriver(pkg codegen.GeneratedPackage, plan propertyPlan) (string, error) {
	g, argsText, err := propertyPrelude(pkg, plan, nil, "")
	if err != nil {
		return "", err
	}
	g.WriteString(`
func main() {
 var req struct { Subject, Protocol string; Options property.Options }
 if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil { panic(err) }
 p := property.Property[input]{Subject: req.Subject, Protocol: req.Protocol, Codec: inputs.Codec, Strategy: inputs.Strategy}
 p.Check = func(_ context.Context, x input) (a verify.Assessment, err error) {
  defer func() { if v := recover(); v != nil { err = fmt.Errorf("predicate execution failed: %v", v) } }()
  a = verify.Assessment{Subject:req.Subject, Protocol:req.Protocol, Outcome:verify.Invalid}
`)
	// Only exact, checked wrapper names enter these calls. Tapes and other
	// execution data are transported on stdin and never become Go source.
	if plan.guard != "" {
		fmt.Fprintf(g, "  if !candidate.%s(%s) { return a,nil }\n", pkg.Exports.Functions[plan.guard], argsText)
	}
	fmt.Fprintf(g, `  a.Outcome = verify.Passed
  if !candidate.%s(%s) {
   a.Outcome = verify.Failed
   a.Failure = verify.FailureID{Domain:"property", Property:%q, Kind:"PREDICATE_FALSE"}
  }
  return a,nil
 }
`, pkg.Exports.Functions[plan.name], argsText, plan.name)
	g.WriteString(` var reply struct { property.Result; Error string }
 result, err := property.Run(context.Background(), p, req.Options)
 reply.Result = result
 if err != nil && !errors.Is(err, shrink.ErrBudget) { reply.Error = err.Error() }
 if err := json.NewEncoder(os.Stdout).Encode(reply); err != nil { panic(err) }
}
`)
	return g.String(), nil
}

// Each distinct mirror gets one domain factory. Scalar generation, list
// framing, bit equality and reduction all use the public property library.
const propertySupport = `import (
 "context"
 "errors"
 "fmt"
 "slices"
 "github.com/reoring/go4t/verify/decision"
 "github.com/reoring/go4t/verify/property"
 "github.com/reoring/go4t/verify/shrink"
)
type domain[T any] struct {
 codec func(string,int64) property.Codec[T]
 property.Codec[T]
 *shrink.Strategy[T]
}
// Only the root uses this default codec to draw; nested strategies reuse
// its site-independent bit equality rather than constructing it per probe.
func bind[T any](codec func(string,int64) property.Codec[T], strategy *shrink.Strategy[T]) domain[T] {
 return domain[T]{codec,codec("",0),strategy}
}
func list[T any](elem domain[T]) domain[[]T] {
  return bind(func(site string, offset int64) property.Codec[[]T] {
   item := site+".item"
   return property.List(site, offset, 3, func(o int64) property.Codec[T] { return elem.codec(item,o) })
  },property.ListStrategy(elem.Strategy,elem.Equal))
}
func enum[T interface{ ~int; String() string }](values ...T) domain[T] {
 names := make([]string,len(values))
 for i,v := range values { names[i] = v.String() }
  return bind(func(site string, offset int64) property.Codec[T] {
  return property.Convert(property.Enum(site,offset,names...),
   func(name string) T { return values[slices.Index(names,name)] }, func(x T) string { return x.String() })
 }, &shrink.Strategy[T]{
  Clone: func(x T) T { return x },
  Smaller: func(a,b T) bool { return a < b },
  Candidates: func(x T, yield func(T) bool) {
    for _,v := range values { if v == x || !yield(v) { return } }
   },
  })
}
`

type propertyGenerator struct {
	strings.Builder
	exports codegen.ExportTable
	domains map[string]propertyShape
}

type propertyShape struct {
	id, typ string
	size    int // maximum nodes including all list elements
}

type propertyField struct {
	name, site string
	propertyShape
}

const maxPropertyNodes = 1024

func (g *propertyGenerator) domain(typ string) (propertyShape, error) {
	if shape, seen := g.domains[typ]; seen {
		if shape.size == 0 {
			return shape, fmt.Errorf("recursive mirror %s", typ)
		}
		return shape, nil
	}
	id := "d" + strconv.Itoa(len(g.domains))
	g.domains[typ] = propertyShape{} // a recursive reference is not a bounded generator
	shape := propertyShape{id: id, typ: typ, size: 1}
	switch typ {
	case "int64", "bool", "string", "float64":
		name := map[string]string{"int64": "Int", "bool": "Bool", "string": "String", "float64": "Float"}[typ]
		fmt.Fprintf(g, "var %s = bind(property.%s, property.%sStrategy())\n", id, name, name)
	default:
		if elem, ok := strings.CutPrefix(typ, "[]"); ok {
			child, err := g.domain(elem)
			if err != nil {
				return shape, err
			}
			shape.typ = "[]" + child.typ
			shape.size += 3 * child.size
			fmt.Fprintf(g, "var %s = list(%s)\n", id, child.id)
		} else if token.IsIdentifier(typ) && token.IsExported(typ) {
			shape.typ = "candidate." + typ
			if variants := g.exports.Variants[typ]; len(variants) > 0 {
				fmt.Fprintf(g, "var %s = enum(", id)
				for _, v := range variants {
					if !v.Enum || !token.IsIdentifier(v.Name) || !token.IsExported(v.Name) {
						return shape, fmt.Errorf("expected a nullary enum, got %s", typ)
					}
					fmt.Fprintf(g, "candidate.%s,", v.Name)
				}
				g.WriteString(")\n")
			} else {
				record, ok := g.exports.Records[typ]
				if !ok {
					return shape, fmt.Errorf("missing record mirror %s", typ)
				}
				fields := make([]propertyField, len(record))
				for i, f := range record {
					if !token.IsIdentifier(f.Name) || !token.IsExported(f.Name) {
						return shape, fmt.Errorf("expected public field %s.%s", typ, f.Name)
					}
					child, err := g.domain(f.Type)
					if err != nil {
						return shape, fmt.Errorf("%s.%s: %w", typ, f.Name, err)
					}
					fields[i] = propertyField{name: f.Name, site: "." + f.Name, propertyShape: child}
				}
				var err error
				shape.size, err = g.product(id, shape.typ, fields)
				if err != nil {
					return shape, err
				}
			}
		} else {
			return shape, errors.New("expected Int, Bool, String, Float, a nullary enum, a record or a List")
		}
	}
	if shape.size > maxPropertyNodes {
		return shape, fmt.Errorf("property input exceeds %d nodes", maxPropertyNodes)
	}
	g.domains[typ] = shape
	return shape, nil
}

// A parameter tuple and a mirror record are the same product. Lift one
// field's ordered neighborhood at a time, leaving all other fields intact.
func (g *propertyGenerator) product(id, typ string, fields []propertyField) (int, error) {
	size := 1
	for _, f := range fields {
		size += f.size
	}
	if size > maxPropertyNodes {
		return 0, fmt.Errorf("property input exceeds %d nodes", maxPropertyNodes)
	}
	fmt.Fprintf(g, "var %s = bind(func(site string, offset int64) property.Codec[%s] {\n", id, typ)
	for i, f := range fields {
		n := i + 1
		if typ == "input" {
			n = i // top-level scalar offsets match sample(N)
		}
		fmt.Fprintf(g, " c%d := %s.codec(site+%q, (offset*131+%d)&0x7fffffffffffffff)\n", i, f.id, f.site, n)
	}
	fmt.Fprintf(g, " return property.Codec[%s]{\n Draw: func(t *decision.Tape, seed,index int64) (x %s, err error) {\n", typ, typ)
	for i, f := range fields {
		fmt.Fprintf(g, "  if x.%s,err = c%d.Draw(t,seed,index); err != nil { return }\n", f.name, i)
	}
	fmt.Fprintf(g, "  return\n },\n Encode: func(t *decision.Tape,x %s) error {\n", typ)
	for i, f := range fields {
		fmt.Fprintf(g, "  if err := c%d.Encode(t,x.%s); err != nil { return err }\n", i, f.name)
	}
	fmt.Fprintf(g, "  return nil\n },\n Equal: func(a,b %s) bool {\n", typ)
	for i, f := range fields {
		fmt.Fprintf(g, "  if !c%d.Equal(a.%s,b.%s) { return false }\n", i, f.name, f.name)
	}
	fmt.Fprintf(g, "  return true\n },\n }\n}, &shrink.Strategy[%s]{\n Clone: func(x %s) %s {\n", typ, typ, typ)
	for _, f := range fields {
		fmt.Fprintf(g, "  x.%s = %s.Clone(x.%s)\n", f.name, f.id, f.name)
	}
	fmt.Fprintf(g, "  return x\n },\n Smaller: func(a,b %s) bool {\n", typ)
	for _, f := range fields {
		fmt.Fprintf(g, "  if !%[1]s.Equal(a.%[2]s,b.%[2]s) { return %[1]s.Smaller(a.%[2]s,b.%[2]s) }\n", f.id, f.name)
	}
	fmt.Fprintf(g, "  return false\n },\n Candidates: func(x %s, yield func(%s)bool) {\n", typ, typ)
	if len(fields) > 0 {
		g.WriteString("  more := true\n")
	}
	for _, f := range fields {
		fmt.Fprintf(g, "  %s.Candidates(x.%s,func(v %s) bool { y := x; y.%s = v; more = yield(y); return more }); if !more { return }\n", f.id, f.name, f.typ, f.name)
	}
	g.WriteString(" },\n})\n")
	return size, nil
}
