package scalarsynth

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/internal/synth"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/modules"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify/smt"
)

// Keep the original requirements separate from the generated declarations.
// A proved auxiliary lemma cannot stand in for a missing original statement.
type proofBatch struct {
	facts  []fact
	lemmas []ast.Decl
	proofs []*ast.ProofDecl // one per fact, in the original order
}

func certify(r request, e *expr, checks *[]Obligation) ([]byte, error) {
	c := r.definitions
	target := *c.target
	target.Body = &ast.Block{Result: body(e, c.args)}
	c.target = &target
	file := &ast.File{Package: c.pkg, Decls: []ast.Decl{&target}}
	names := map[string]bool{c.name: true}
	for _, group := range [][]fact{c.facts, r.invariants} {
		for _, f := range group {
			names[f.law.Name] = true
		}
	}
	authored := make(map[string]*ast.ProofDecl, len(r.proofs))
	for _, proof := range r.proofs {
		authored[proof.Name] = proof
	}

	// Check lemmas before bridges so auto need not unfold earlier uses of the
	// target. The entire first batch stays frozen when adding the second.
	var independent map[string]string // invariant or private lemma -> owner
	add := func(facts []fact) proofBatch {
		batch := proofBatch{facts: facts, proofs: make([]*ast.ProofDecl, len(facts))}
		start := len(file.Decls)
		for i, f := range facts {
			if proof := authored[f.law.Name]; proof != nil {
				batch.proofs[i] = proof
				continue
			}
			lemma, tactic := scalarProof(c, e, f, names)
			if lemma != nil {
				if independent != nil {
					independent[lemma.Name] = f.law.Name
				}
				file.Decls = append(file.Decls, lemma, inlineProof(lemma, &ast.TAuto{}))
			}
			batch.proofs[i] = inlineProof(f.law, tactic)
		}
		batch.lemmas = file.Decls[start:]
		for i, f := range facts {
			file.Decls = append(file.Decls, f.law, batch.proofs[i])
		}
		return batch
	}
	definitions := add(c.facts)
	source := format.File(file)
	if err := checkScalarSource(c, source, nil, definitions); err != nil {
		return nil, failure("definition", "UNKNOWN", "checking definition: %w", err)
	}
	if len(r.invariants) == 0 {
		return source, nil
	}
	independent = make(map[string]string, len(r.invariants))
	for _, inv := range r.invariants {
		if err := checkInvariant(c, e, inv, checks); err != nil {
			return nil, err
		}
		independent[inv.law.Name] = inv.law.Name
	}
	invariants := add(r.invariants)
	source = format.File(file)
	if err := checkScalarSource(c, source, independent, definitions, invariants); err != nil {
		return nil, failure("obligations", "UNKNOWN", "checking emitted program: %w", err)
	}
	return source, nil
}

func inlineProof(law *ast.LawDecl, tactic ast.Tactic) *ast.ProofDecl {
	proof := &ast.ProofDecl{Name: law.Name, Inline: true, Body: tactic, Params: make([]ast.Param, len(law.Params))}
	for i, p := range law.Params {
		proof.Params[i].Name = p.Name
	}
	return proof
}

func checkScalarSource(c contract, source []byte, independent map[string]string, batches ...proofBatch) error {
	file, err := parser.Parse(string(source))
	if err != nil {
		return err
	}
	if file.Package != c.pkg || len(file.Imports) != 0 || len(file.Decls) == 0 || !synth.SameStatement(c.target, file.Decls[0]) {
		return fmt.Errorf("statement preservation: changed package, signature or frozen body")
	}
	rest := file.Decls[1:]
	consume := func(want ast.Decl) bool {
		if len(rest) == 0 || !synth.SameStatement(want, rest[0]) {
			return false
		}
		rest = rest[1:]
		return true
	}
	for _, batch := range batches {
		for _, decl := range batch.lemmas {
			if !consume(decl) {
				return fmt.Errorf("statement preservation: missing or changed auxiliary declaration")
			}
		}
		for i, f := range batch.facts {
			if !consume(f.law) {
				return fmt.Errorf("statement preservation: missing or changed law %s", f.law.Name)
			}
			if !consume(batch.proofs[i]) {
				return fmt.Errorf("statement preservation: missing or changed proof %s", f.law.Name)
			}
		}
	}
	if len(rest) != 0 {
		return fmt.Errorf("statement preservation: unexpected declaration at %s", rest[0].GetPos())
	}
	if len(independent) != 0 {
		for _, decl := range file.Decls {
			if proof, ok := decl.(*ast.ProofDecl); ok {
				if err := checkRewrites(proof, independent); err != nil {
					return err
				}
			}
		}
	}
	mods, err := modules.LoadStandalone(file)
	if err != nil {
		return err
	}
	program, err := types.Check(mods)
	if err != nil {
		return err
	}
	if len(independent) != 0 {
		// Prelude collisions can qualify names even in a standalone file.
		hidden := make(map[string]bool, len(independent))
		for name := range program.Laws {
			if program.Owners[name] == file.Package && independent[program.ModuleNames[name]] != "" {
				hidden[name] = true
			}
		}
		if len(hidden) != len(independent) {
			return fmt.Errorf("statement preservation: missing independent declaration")
		}
		if failures := laws.CheckIndependent(program, hidden); len(failures) != 0 {
			return fmt.Errorf("checking independent proofs: %w", failures[0])
		}
	}
	if failures := laws.CheckProgram(program); len(failures) != 0 {
		return failures[0]
	}
	return nil
}

// CheckIndependent controls automatic search, not explicit rewrites. Only an
// exact generated bridge can have its own private lemma.
func checkRewrites(proof *ast.ProofDecl, independent map[string]string) error {
	var err error
	ast.Walk(proof.Body, func(n ast.Node) {
		if t, ok := n.(*ast.TRewrite); ok {
			owner := independent[t.Law.Name]
			if owner != "" && (owner != proof.Name || owner == t.Law.Name) {
				err = fmt.Errorf("proof %s cannot rewrite invariant %s", proof.Name, owner)
			}
		}
	})
	return err
}

// Prove a scalar statement with the chosen value as an explicit argument,
// then instantiate it at the original call. The bridge itself must check.
func scalarProof(c contract, e *expr, f fact, names map[string]bool) (*ast.LawDecl, ast.Tactic) {
	law := f.law
	// A projection may normalize to a bare binder, which cannot be a rewrite
	// pattern. Either arm can project a binder, even when the other
	// returns a constant. Let auto check these guarded choices directly.
	_, projection := law.RHS.(*ast.Ident)
	_, binder := law.LHS.(*ast.Ident)
	if binder || e.Op == "field" || law.Requires != nil && projection && e.Op == "ite" && (e.B.Op == "field" || e.C.Op == "field") {
		return nil, &ast.TAuto{}
	}
	lemma := *law
	lemma.Name = "_result_" + law.Name
	for names[lemma.Name] {
		lemma.Name += "_"
	}
	names[lemma.Name] = true
	args := make([]ast.Expr, 0, len(law.Params)+1)
	for _, p := range law.Params {
		args = append(args, &ast.Ident{Name: p.Name})
	}
	if f.order == nil {
		// Calls on different tuples must not share one chosen value.
		lemma.LHS = body(e, callArgs(law.LHS, c.name))
		lemma.RHS = body(e, callArgs(law.RHS, c.name))
	} else {
		result := "chosen"
		for slices.Contains(f.order, result) || names[result] {
			result += "_"
		}
		lemma.Params = make([]ast.Param, len(law.Params)+1)
		copy(lemma.Params, law.Params)
		lemma.Params[len(law.Params)] = ast.Param{Name: result, Type: c.target.Ret}
		var call *ast.Call
		bind := func(x ast.Expr) ast.Expr {
			if use, ok := x.(*ast.Call); ok {
				call = use
				return &ast.Ident{Name: result}
			}
			return x
		}
		lemma.LHS, lemma.RHS = mapScalar(law.LHS, bind), mapScalar(law.RHS, bind)
		guard := &ast.Binary{Op: "==", L: &ast.Ident{Name: result}, R: body(e, f.order)}
		lemma.RequiresClauses = nil
		lemma.Requires = guard
		if law.Requires != nil {
			lemma.Requires = &ast.Binary{Op: "&&", L: law.Requires, R: guard}
		}
		args = append(args, call)
	}
	return &lemma, &ast.TRewrite{Law: &ast.Ident{Name: lemma.Name}, Args: args, Body: &ast.TRefl{}}
}

func checkInvariant(c contract, e *expr, inv fact, checks *[]Obligation) error {
	name := inv.law.Name
	c.law = inv.relation // Only this invariant, never the defining assumptions.
	var condition string
	if inv.order == nil {
		condition = violatesTerm(term(e), inv.relation)
	} else {
		condition = "(not " + c.holds(term(e)) + ")"
	}
	bad := c.refute(checks, "independent", name, 0, condition)
	switch bad.Status {
	case smt.UNSAT:
		return nil
	case smt.SAT:
		// Replay below.
	default:
		return failure("obligations", "UNKNOWN", "invariant %s: %s", name, bad.Reason)
	}

	// A model only proposes inputs. Execute the frozen choice on them and
	// recheck the actual result, not the symbolic expression, against the law.
	args := make([]int64, len(bad.Model))
	for i, v := range bad.Model {
		args[i] = v.(int64)
	}
	value := e.Value(args)
	if inv.order == nil {
		other := e.Value([]int64{args[1], args[0]})
		if value == other {
			return failure("obligations", "UNKNOWN", "invariant %s: swap witness did not replay", name)
		}
		return failure("obligations", "COUNTEREXAMPLE", "invariant %s: %s(%d, %d)=%d != %s(%d, %d)=%d", name, c.name, args[0], args[1], value, c.name, args[1], args[0], other)
	}
	var literal, actual string
	if c.result == "bool" {
		actual = strconv.FormatBool(value != 0)
		literal = actual
	} else {
		literal, actual = bits(value), strconv.FormatInt(value, 10)
	}
	replay := query(c, 0, "(and "+pinned(args)+" "+c.holds(literal)+")")
	if replay.Status == smt.SAT {
		return failure("obligations", "UNKNOWN", "invariant %s: witness did not replay", name)
	}
	if replay.Status != smt.UNSAT {
		return failure("obligations", "UNKNOWN", "checking invariant %s witness: %s", name, replay.Reason)
	}
	return failure("obligations", "COUNTEREXAMPLE", "invariant %s: %s inputs=%v actual=%s", name, c.name, args, actual)
}
