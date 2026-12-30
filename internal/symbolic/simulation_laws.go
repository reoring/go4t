package symbolic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

// Parsing, typing and the final native checker are synchronous. Bound the
// whole batch as well as the ordinary checker's fuel for each individual law.
const (
	maxSimulationRows  = 1024
	maxSimulationBytes = 1 << 20
)

type simulationLaws struct {
	bytes.Buffer
	prefix, state string
	want          []ast.Expr
}

func newSimulationLaws(m *Model, predicates []string) (*simulationLaws, error) {
	prefix := proofPrefix(m) + "May"
	b := &simulationLaws{prefix: prefix, state: prefix + "State", want: make([]ast.Expr, len(predicates))}
	// Never interpolate the submitted bit zero. A fresh binder keeps even a
	// target named s callable. Other bits may only be scalar expressions on s.
	fmt.Fprintf(b, "package %s\nfunc %sP0(%s State) Bool { !%s(%s) }\n", m.Package, prefix, b.state, m.Target, b.state)
	for i, text := range predicates {
		if i == 0 {
			continue
		}
		if len(text) > 64<<10 || len(text) > maxSimulationBytes-b.Len() {
			return nil, cut("SIMULATION_LIMIT")
		}
		// ParseExpr permits trailing semicolons and comments; neither belongs
		// in a rendered scalar nor may it consume part of a generated law.
		if strings.ContainsAny(text, "/;\r\n") {
			return nil, errors.New("invalid simulation predicate")
		}
		x, err := parser.ParseExpr(text, ast.Pos{Line: 1, Col: 1})
		if err != nil {
			return nil, errors.New("invalid simulation predicate")
		}
		b.want[i] = x
		fmt.Fprintf(b, "func %sP%d(s State) Bool { (%s) }\n", prefix, i, text)
	}
	return b, nil
}

func (b *simulationLaws) block(word uint64) error {
	fmt.Fprintf(b, "func %sB%d(s State) Bool { ", b.prefix, word)
	for i := range b.want {
		if i != 0 {
			b.WriteString(" && ")
		}
		if word&(1<<i) == 0 {
			b.WriteByte('!')
		}
		fmt.Fprintf(b, "%sP%d(s)", b.prefix, i)
	}
	b.WriteString(" }\n")
	if b.Len() > maxSimulationBytes {
		return cut("SIMULATION_LIMIT")
	}
	return nil
}

// One implication per source/event makes all other sources unrestricted.
// It also avoids an unsatisfiable requires clause for a disabled event or a
// block with no concrete preimage. Exclusion negates the *whole* target set.
func (b *simulationLaws) transition(ctx context.Context, m *Model, from uint64, event int, targets []uint64, exclude bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e := m.Events[event]
	// Keep step a direct law argument so the planner can split its guards
	// before normalizing the same open record through each projected field.
	name := fmt.Sprintf("%sRow%d_%d", b.prefix, from, event)
	if len(targets) == 0 {
		fmt.Fprintf(b, "law %s(%s State) { if ", name, b.state)
	} else {
		fmt.Fprintf(b, "law %s(%s State) { %sContains(%s, step(%s, %s)) }\n", name, b.state, name, b.state, b.state, e)
		fmt.Fprintf(b, "func %sContains(%s State, %sNext State) Bool { if ", name, b.state, b.prefix)
	}
	if m.Allowed != "" {
		fmt.Fprintf(b, "%s(%s, %s) && ", m.Allowed, b.state, e)
	}
	fmt.Fprintf(b, "%sB%d(%s) {\n", b.prefix, from, b.state)
	if len(targets) == 0 {
		b.WriteString("false")
	} else {
		if exclude {
			b.WriteByte('!')
		}
		b.WriteByte('(')
		for i, target := range targets {
			if i != 0 {
				b.WriteString(" || ")
			}
			fmt.Fprintf(b, "%sB%d(%sNext)", b.prefix, target, b.prefix)
		}
		b.WriteByte(')')
	}
	b.WriteString("\n} else { true } }\n")
	if b.Len() > maxSimulationBytes {
		return cut("SIMULATION_LIMIT")
	}
	return nil
}

func (b *simulationLaws) projection(m *Model, p *types.Program) bool {
	entry := p.Modules[len(p.Modules)-1]
	decls := entry.Files[len(entry.Files)-1].Decls
	events := p.DataTypes["Event"].Ctors
	if len(events) != len(m.Events) {
		return false
	}
	for i, e := range events {
		if p.ModuleNames[e.Name] != m.Events[i] || p.Owners[e.Name] != entry.Path {
			return false
		}
	}
	v := certificateView{certificate{m: m, state: b.state}, p, entry.Path}
	for i, want := range b.want {
		f, ok := decls[i].(*ast.FuncDecl)
		if !ok || f.Body == nil || len(f.Body.Stmts) != 0 {
			return false
		}
		if i == 0 {
			not, ok := f.Body.Result.(*ast.Unary)
			if !ok || not.Op != "!" || !v.predicate(not.X, m.Target) {
				return false
			}
			v.state = "s"
		} else if !v.scalar(f.Body.Result, want) {
			return false
		}
	}
	return true
}

// Keep the generated statements byte-for-byte fixed. Only append proof
// declarations from the planner, then reparse, type-check and prove them.
func (b *simulationLaws) check(ctx context.Context, m *Model, tactics *string) error {
	file, draft, err := checkProofFile(ctx, m, b.Bytes())
	if err != nil {
		return err
	}
	if !b.projection(m, draft) {
		return errors.New("invalid simulation projection")
	}
	// Only new evidence is planned. Rechecks rebuild statements from the
	// selected graph and replay the recorded tactics without searching.
	planning := tactics == nil || *tactics == ""
	scripts := &ast.File{Package: m.Package}
	branches := 0
	for _, decl := range file.Decls {
		law, ok := decl.(*ast.LawDecl)
		if !ok {
			continue
		}
		proof := &ast.ProofDecl{Name: law.Name, Params: draft.Proofs[law.Name].Decl.Params, Body: &ast.TRefl{}}
		if planning && strings.HasPrefix(law.Name, b.prefix+"Row") {
			body, count, failure := laws.SuggestSymbolicProof(ctx, draft, law.Name, b.prefix+"Field")
			if err := ctx.Err(); err != nil {
				return err
			}
			if failure != nil {
				return simulationFailure(failure)
			}
			branches += count
			if branches > laws.StepLimit {
				return cut("SIMULATION_LIMIT")
			}
			proof.Body = body
		}
		scripts.Decls = append(scripts.Decls, proof)
	}
	var suffix []byte
	if planning {
		_, suffix, _ = bytes.Cut(format.File(scripts), []byte{'\n'})
	} else {
		suffix = []byte(*tactics)
	}
	if len(suffix) > maxSimulationBytes-b.Len() {
		return cut("SIMULATION_LIMIT")
	}
	b.Write(suffix)
	checked, p, err := checkProofFile(ctx, m, b.Bytes())
	if err != nil {
		return err
	}
	n := len(file.Decls)
	if len(checked.Decls) != n+len(scripts.Decls) {
		return errors.New("unexpected simulation declarations")
	}
	for i, d := range checked.Decls[n:] {
		proof, ok := d.(*ast.ProofDecl)
		if !ok || proof.Name != scripts.Decls[i].(*ast.ProofDecl).Name {
			return errors.New("missing simulation proof")
		}
		if _, valid := proofTactic(proof.Body); !valid {
			return errors.New("unexpected simulation tactic")
		}
	}
	// load rejects auto/sample in the model. The appended proofs contain
	// neither auto nor rewrites, so no implicit lemma or solver is involved.
	failures := laws.CheckProgram(p)
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, d := range failures {
		if laws.IsFuelFailure(d) {
			return simulationFailure(d)
		}
	}
	if len(failures) != 0 {
		return simulationFailure(failures[0])
	}
	if tactics != nil && planning {
		*tactics = string(suffix)
	}
	return nil
}

func simulationFailure(d *types.Error) error {
	status, reason := proofFailure(d)
	if status == "BOUNDED" {
		return cut(reason)
	}
	return errors.New(reason)
}
