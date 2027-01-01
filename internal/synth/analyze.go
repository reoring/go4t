package synth

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// Analyze resolves the finite fragment without giving the missing function a
// body. Only Emit may submit a completed program to the ordinary compiler.
func Analyze(source string) (*Table, error) {
	a, err := resolveContract(source)
	if err != nil {
		return nil, err
	}
	if err := a.solve(); err != nil {
		return nil, err
	}
	return a.Table, nil
}

type analysis struct {
	*Table
	constructors map[string]operand
	local        map[string]*ast.TypeDecl
	helpers      map[string]*claimHelper
	input        layout
	result       []string
	rows         int
	instances    int
	equations    []equation
}

func analysisError(n ast.Node, format string, args ...any) *types.Error {
	return &types.Error{Pos: n.GetPos(), End: n.GetEnd(), Msg: fmt.Sprintf(format, args...)}
}

// Resolve all declarations and preflight both products before allocating any
// rows. In particular a conflict in a prefix cannot mask a later budget error.
func resolveContract(source string) (*analysis, error) {
	file, err := parser.ParseSynth(source)
	if err != nil {
		return nil, err
	}
	if len(file.Imports) != 0 {
		return nil, analysisError(&file.Imports[0], "UNSUPPORTED: synthesis does not allow imports")
	}
	for _, decl := range file.Decls {
		switch decl.(type) {
		case *parser.SpecDecl, *parser.AnyDecl:
			if _, err := CheckInput(file); err != nil {
				return nil, err
			}
			return nil, analysisError(decl, "UNSUPPORTED: use go4t synth FILE.gt --bundle NEW_DIR for scalar specifications and explicit selection")
		}
	}
	rules, err := expandRules(file)
	if err != nil {
		return nil, err
	}
	return resolveExpanded(file, rules)
}

func resolveExpanded(file *ast.File, rules *ruleExpansion) (*analysis, error) {
	a := &analysis{
		Table:        &Table{File: file, Domains: map[string][]string{"Bool": {"false", "true"}}, rules: rules},
		constructors: make(map[string]operand),
		local:        make(map[string]*ast.TypeDecl),
	}
	laws := make(map[string]*ast.LawDecl)
	proofs := make(map[string]bool)
	for i, decl := range file.Decls {
		// Strip only the role marker. The embedded law retains its identity,
		// position and place among expanded rows and separate proofs.
		if inv, ok := decl.(*parser.InvariantDecl); ok {
			if a.obligations == nil {
				a.obligations = make(map[string]bool)
			}
			a.obligations[inv.Name] = true
			decl = inv.LawDecl
			file.Decls[i] = decl
		}
		switch d := decl.(type) {
		case *ast.TypeDecl:
			if err := a.declareType(d, laws); err != nil {
				return nil, err
			}
		case *ast.FuncDecl:
			if d.Extern != nil {
				return nil, analysisError(d, "UNSUPPORTED: extern functions are not allowed in synthesis")
			}
			if d.Body == nil && (a.Target != nil || len(d.TParams) != 0) {
				return nil, analysisError(d, "UNSUPPORTED: expected exactly one monomorphic synth func")
			}
			if err := valueName(d, d.Name); err != nil {
				return nil, err
			}
			if d.Name == "main" {
				return nil, analysisError(d, "main must have type func() IO[Unit]")
			}
			if laws[d.Name] != nil || a.constructors[d.Name].typ != "" || a.hasFunction(d.Name) {
				return nil, a.statementError(d.Name, rules.explain(file, analysisError(d, "duplicate declaration %s", d.Name), laws[d.Name]))
			}
			if d.Body == nil {
				a.Target = d
			} else {
				if a.helpers == nil {
					a.helpers = make(map[string]*claimHelper)
				}
				a.helpers[d.Name] = &claimHelper{decl: d}
			}
		case *ast.LawDecl:
			if len(d.TParams) != 0 {
				return nil, a.statementError(d.Name, analysisError(d, "UNSUPPORTED: synthesis laws must be monomorphic"))
			}
			if reserved(d.Name) {
				return nil, a.statementError(d.Name, rules.explain(file, analysisError(d, "identifier %q uses reserved prefix", d.Name), d))
			}
			if prior := laws[d.Name]; prior != nil {
				return nil, a.statementError(d.Name, rules.explain(file, analysisError(d, "duplicate law %s", d.Name), prior, d))
			}
			if a.hasFunction(d.Name) || a.constructors[d.Name].typ != "" {
				return nil, a.statementError(d.Name, rules.explain(file, analysisError(d, "duplicate declaration %s", d.Name), d))
			}
			laws[d.Name] = d
		case *ast.ProofDecl:
			if proofs[d.Name] {
				return nil, a.statementError(d.Name, analysisError(d, "duplicate proof %s", d.Name))
			}
			proofs[d.Name] = true
		default:
			return nil, analysisError(d, "UNSUPPORTED: expected a local enum, input record, synth func, law or proof")
		}
	}
	if a.Target == nil {
		return nil, &types.Error{Pos: file.PackagePos, End: file.PackageEnd, Msg: "expected one synth func signature"}
	}
	if len(laws) == 0 {
		return nil, analysisError(a.Target, "synthesis requires at least one law")
	}
	if len(laws) == len(a.obligations) {
		return nil, analysisError(a.Target, "synthesis requires at least one defining law; invariants cannot define %s", a.Target.Name)
	}
	params := a.Target.Params
	var record *ast.TypeDecl
	if len(params) == 1 {
		if t, ok := params[0].Type.(*ast.TypeName); ok && len(t.Args) == 0 && a.Domains[t.Name] == nil {
			record = a.local[t.Name]
		}
	}
	var err error
	a.input, a.rows, err = a.parameters(params, record, maxRows, "input row")
	if err != nil {
		return nil, err
	}
	if rules != nil && record == nil {
		return nil, analysisError(rules.source, "UNSUPPORTED: rules require a single finite record target")
	}
	a.Axes = a.input.axes
	resultType, err := a.finiteType(a.Target.Ret)
	if err != nil {
		return nil, err
	}
	a.result = a.Domains[resultType]
	if len(a.obligations) != 0 {
		a.claims = make(map[*ast.LawDecl]claimPlan, len(a.obligations))
	}
	claimInstances := 0
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.LawDecl:
			if a.obligations[d.Name] {
				var claim claimPlan
				if err := a.invariant(d, resultType, &claim); err != nil {
					return nil, a.statementError(d.Name, err)
				}
				// Charge original inputs satisfying this guard, not projected
				// leaves or individual calls within a tuple.
				count := claim.guard.count(a.rows)
				if count > maxInstances-claimInstances {
					return nil, &Failure{Phase: "obligations", Outcome: "UNKNOWN",
						Err: analysisError(d, "UNKNOWN: obligation assignment limit exceeded (%d) at invariant %s", maxInstances, d.Name)}
				}
				claimInstances += count
				a.claims[d] = claim
			} else if err := a.equation(d, resultType); err != nil {
				return nil, rules.explain(file, err, d)
			}
		case *ast.ProofDecl:
			if err := resolveProof(d, laws[d.Name]); err != nil {
				return nil, a.statementError(d.Name, rules.explain(file, err, laws[d.Name]))
			}
		}
	}
	// Check binder types first so an equation over a different record is
	// diagnosed as a type error, not just an unused payload declaration.
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.TypeDecl); ok && a.Domains[d.Name] == nil && d != record {
			return nil, analysisError(d, "UNSUPPORTED: record %s must be the sole synthesis input", d.Name)
		}
		if d, ok := decl.(*ast.FuncDecl); ok && d != a.Target && !a.helpers[d.Name].used {
			return nil, analysisError(d, "UNSUPPORTED: function %s is not used as an invariant helper", d.Name)
		}
	}
	return a, nil
}

func (a *analysis) hasFunction(name string) bool {
	return a.Target != nil && a.Target.Name == name || a.helpers[name] != nil
}

// Explicit proofs are preserved for checking against the completed body.
// Sampled laws, even under a nested tactic, cannot supply proof evidence.
func resolveProof(d *ast.ProofDecl, law *ast.LawDecl) error {
	if law == nil {
		return analysisError(d, "proof %s has no law %s", d.Name, d.Name)
	}
	if len(d.Params) != len(law.Params) {
		return analysisError(d, "proof %s: want %d parameters, got %d", d.Name, len(law.Params), len(d.Params))
	}
	if !d.Inline {
		if _, err := bindNames(d.Params); err != nil {
			return err
		}
	}
	var err error
	ast.Walk(d.Body, func(n ast.Node) {
		if _, sampled := n.(*ast.TSample); sampled && err == nil {
			err = analysisError(n, "UNSUPPORTED: sample(N) is not a checked proof")
		}
	})
	return err
}

func reserved(name string) bool {
	return strings.HasPrefix(name, "dict_") || strings.HasPrefix(name, "ext_")
}

func valueName(n ast.Node, name string) error {
	if reserved(name) {
		return analysisError(n, "identifier %q uses reserved prefix", name)
	}
	first, _ := utf8.DecodeRuneInString(name)
	if first != '_' && !unicode.IsLower(first) {
		return analysisError(n, "value name must start with a lower-case letter")
	}
	return nil
}

func builtinType(name string) bool {
	switch name {
	case "Bool", "Int", "Float", "String", "GoError", "IO", "Map", "Set", "Array", "Fiber", "Ref", "MutMap", "Chan", "RecvChan", "SendChan":
		return true
	}
	if suffix, ok := strings.CutPrefix(name, "Tuple"); ok {
		n, err := strconv.Atoi(suffix)
		return err == nil && n >= 2 && strconv.Itoa(n) == suffix
	}
	return false
}

func (a *analysis) declareType(d *ast.TypeDecl, laws map[string]*ast.LawDecl) error {
	if len(d.TParams) != 0 || len(d.Ctors) == 0 {
		return analysisError(d, "UNSUPPORTED: expected a nonempty monomorphic enum or input record")
	}
	if builtinType(d.Name) || a.local[d.Name] != nil {
		return analysisError(d, "duplicate declaration %s", d.Name)
	}
	a.local[d.Name] = d
	first, _ := utf8.DecodeRuneInString(strings.TrimLeft(d.Name, "_"))
	if !unicode.IsUpper(first) {
		return analysisError(d, "type name must be capitalised")
	}
	// Without imports or custom instances these are the only classes
	// derivable for a type with no type parameters (SPEC §7.2).
	derived := make(map[string]bool)
	for _, class := range d.Deriving {
		switch class {
		case "Eq", "Ord", "Debug", "Show":
		default:
			return analysisError(d, "cannot derive %s for local type %s", class, d.Name)
		}
		if derived[class] {
			return analysisError(d, "duplicate deriving class %s for %s", class, d.Name)
		}
		derived[class] = true
	}
	if derived["Ord"] && !derived["Eq"] {
		return analysisError(d, "deriving Ord for %s requires an Eq instance", d.Name)
	}
	var values []string
	if len(d.Ctors) != 1 || len(d.Ctors[0].FieldNames) == 0 {
		values = make([]string, len(d.Ctors))
	} else if derived["Show"] && len(d.Ctors[0].Fields) != 1 {
		return analysisError(d, "deriving Show is only supported for enums and single-field newtypes")
	}
	for i := range d.Ctors {
		c := &d.Ctors[i]
		if values != nil && len(c.Fields) != 0 {
			return analysisError(c, "UNSUPPORTED: enum constructor %s must be nullary", c.Name)
		}
		first, _ := utf8.DecodeRuneInString(strings.TrimLeft(c.Name, "_"))
		if !unicode.IsUpper(first) {
			return analysisError(c, "constructor name must be capitalised")
		}
		if a.constructors[c.Name].typ != "" || laws[c.Name] != nil || a.hasFunction(c.Name) {
			return a.statementError(c.Name, analysisError(c, "duplicate declaration %s", c.Name))
		}
		if values != nil {
			values[i] = c.Name
		}
		a.constructors[c.Name] = operand{typ: d.Name, width: len(values), literal: i}
	}
	if values != nil {
		a.Domains[d.Name] = values
	}
	return nil
}

func (a *analysis) knownType(name string) bool {
	return a.local[name] != nil || builtinType(name) || name == "Ordering" || name == "Unit"
}

func (a *analysis) finiteType(t ast.Type) (string, error) {
	n, ok := t.(*ast.TypeName)
	if !ok || len(n.Args) != 0 {
		return "", analysisError(t, "UNSUPPORTED: expected Bool or a local enum")
	}
	if a.Domains[n.Name] != nil {
		return n.Name, nil
	}
	if n.Name == "Int" {
		return "", analysisError(t, "UNSUPPORTED: type Int is not Bool or a local enum; use go4t synth FILE.gt --bundle NEW_DIR for scalar synthesis")
	}
	if a.knownType(n.Name) {
		return "", analysisError(t, "UNSUPPORTED: type %s is not Bool or a local enum", n.Name)
	}
	return "", analysisError(t, "unknown type %s", n.Name)
}

func bindNames(params []ast.Param) (map[string]int, error) {
	scope := make(map[string]int, len(params))
	for i := range params {
		p := &params[i]
		if err := valueName(p, p.Name); err != nil {
			return nil, err
		}
		if _, ok := scope[p.Name]; ok {
			return nil, analysisError(p, "duplicate parameter %s", p.Name)
		}
		scope[p.Name] = i
	}
	return scope, nil
}

// A layout indexes either scalar parameters or the fields of one record.
// For a record law only binder changes: the axes still identify the original
// target projections and the assignment number is already the input row.
type layout struct {
	record *ast.TypeDecl
	binder string
	axes   []Axis
	index  map[string]int
}

func (a *analysis) parameters(params []ast.Param, decl *ast.TypeDecl, limit int, stage string) (layout, int, error) {
	scope := layout{record: decl}
	if decl != nil {
		record := &decl.Ctors[0]
		scope.binder = params[0].Name
		if err := valueName(&params[0], scope.binder); err != nil {
			return layout{}, 0, err
		}
		scope.axes = make([]Axis, len(record.Fields))
		scope.index = make(map[string]int, len(record.Fields))
		for i, name := range record.FieldNames {
			if err := valueName(record, name); err != nil {
				return layout{}, 0, err
			}
			if _, ok := scope.index[name]; ok {
				return layout{}, 0, analysisError(record, "duplicate field %s in constructor %s", name, record.Name)
			}
			scope.index[name] = i
			scope.axes[i] = Axis{Parameter: scope.binder, Field: name}
		}
	} else {
		names, err := bindNames(params)
		if err != nil {
			return layout{}, 0, err
		}
		scope.index = names
		scope.axes = make([]Axis, len(params))
		for i, p := range params {
			scope.axes[i].Parameter = p.Name
		}
	}
	count := 1
	for i := len(scope.axes) - 1; i >= 0; i-- {
		var t ast.Type
		if scope.record != nil {
			t = scope.record.Ctors[0].Fields[i]
		} else {
			t = params[i].Type
		}
		typ, err := a.finiteType(t)
		if err != nil {
			return layout{}, 0, err
		}
		if decl != nil && typ != "Bool" {
			// No imports or instances: an enum field can satisfy a record's
			// derived class only by deriving that same class itself.
			for _, class := range decl.Deriving {
				if !slices.Contains(a.local[typ].Deriving, class) {
					return layout{}, 0, analysisError(t, "deriving %s for %s requires %s[%s]", class, decl.Name, class, typ)
				}
			}
		}
		width := len(a.Domains[typ])
		if count > limit/width {
			var where ast.Node = t
			if decl == nil {
				where = &params[i]
			}
			return layout{}, 0, analysisError(where, "UNKNOWN: %s limit exceeded (%d)", stage, limit)
		}
		scope.axes[i].Type, scope.axes[i].Stride = typ, count
		count *= width
	}
	return scope, count, nil
}
