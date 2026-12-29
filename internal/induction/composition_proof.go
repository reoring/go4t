package induction

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
)

func certifyComposition(sys *System, plan compositionPlan, selected []compositionHelper, regionID string) compositionAttempt {
	a := compositionAttempt{Proof: Proof{Subject: sys.Subject, Region: regionID,
		Base: "NOT_RUN", Preservation: "NOT_RUN", Consequence: "NOT_RUN"}}
	prefix := compositionPrefix(sys)
	source, names := a.compositionSource(sys, plan, selected, prefix)
	independent := make(map[string]bool, len(names))
	for _, name := range names {
		independent[name] = true
	}

	// Try refl (under an explicit event split where applicable) first. Only
	// stuck laws get a single planner traversal, never one budget per arm.
	for pass := 0; ; pass++ {
		file, program, err := checkCompositionSource(sys, plan, selected, source)
		if err != nil {
			a.Proof.Reason = err.Error()
			for i := range a.Obligations {
				a.Obligations[i].Status, a.Obligations[i].Reason = "NOT_RUN", ""
			}
			return a
		}
		a.Proof.Checks++
		failures := laws.CheckIndependent(program, independent)
		if len(failures) == 0 {
			a.Proof.Checks++
			failures = laws.CheckProgram(program)
		}
		// Explicit, dependency-free proofs are all visited. Retain failures
		// from planning unchanged laws, in particular any exhausted budget.
		for i := range a.Obligations {
			if a.Obligations[i].Status == "NOT_RUN" {
				a.Obligations[i].Status = "PROVED"
			}
		}
		// Attribute failures by checked spans, never by diagnostic text.
		for _, d := range failures {
			i := slices.IndexFunc(names, func(name string) bool {
				law := program.Laws[name]
				return d.File == sys.ProofFile && law.Decl.Pos.Line <= d.Pos.Line && d.Pos.Line <= law.Proof.Decl.End.Line
			})
			if i < 0 {
				// A failure outside the generated laws invalidates the whole view.
				for j := range a.Obligations {
					a.Obligations[j].Status, a.Obligations[j].Reason = proofFailure(d)
				}
				a.summarizeComposition()
				return a
			}
			o := &a.Obligations[i]
			if o.Status == "PROVED" || laws.IsFuelFailure(d) {
				o.Status, o.Reason = proofFailure(d)
			}
		}
		if pass == 0 && len(failures) != 0 && a.refineComposition(file, program, prefix+"Field") {
			source = format.File(file)
			continue
		}
		if a.summarizeComposition() && len(failures) == 0 {
			a.Proof.Source = source
		}
		return a
	}
}

// Keep the unqualified syntax for tactic edits. The validator and both law
// checks use the resolved copy of exactly the bytes under consideration.
func checkCompositionSource(sys *System, plan compositionPlan, selected []compositionHelper, source []byte) (*ast.File, *types.Program, error) {
	file, err := parser.Parse(string(source))
	if err != nil {
		return nil, nil, fmt.Errorf("parsing certificate: %w", err)
	}
	file.Name = sys.ProofFile
	mods := slices.Clone(sys.Modules)
	entry := *mods[len(mods)-1]
	entry.Files = append(slices.Clip(entry.Files), file)
	mods[len(mods)-1] = &entry
	program, err := types.Check(mods)
	if err != nil {
		return nil, nil, fmt.Errorf("checking certificate types: %w", err)
	}
	if err := validateComposition(sys, plan, selected, program); err != nil {
		return nil, nil, fmt.Errorf("invalid certificate: %w", err)
	}
	return file, program, nil
}

func (a *compositionAttempt) refineComposition(file *ast.File, program *types.Program, field string) bool {
	changed := false
	i := 0
	for _, d := range file.Decls {
		proof, ok := d.(*ast.ProofDecl)
		if !ok {
			continue
		}
		o := &a.Obligations[i]
		i++
		if o.Kind == "base" || o.Status != "UNKNOWN" {
			continue
		}
		body, branches, failure := laws.SuggestInductiveProof(program, proof.Name, field)
		a.Proof.Branches += branches
		if failure != nil {
			o.Status, o.Reason = proofFailure(failure)
			continue
		}
		proof.Body = body
		o.Status, o.Reason = "NOT_RUN", "" // a suggestion is not a proof
		changed = true
	}
	return changed
}

func (a *compositionAttempt) summarizeComposition() bool {
	p := &a.Proof
	p.Base, p.Preservation, p.Consequence = "PROVED", "PROVED", "PROVED"
	complete := true
	for _, o := range a.Obligations {
		if o.Status == "PROVED" {
			continue
		}
		complete = false
		var status *string
		switch o.Kind {
		case "base":
			status = &p.Base
		case "preservation", "frame":
			status = &p.Preservation
		case "consequence", "effect":
			status = &p.Consequence
		}
		if *status != "BOUNDED" {
			*status = o.Status
		}
		if p.Reason == "" || o.Status == "BOUNDED" {
			p.Reason = o.Reason
		}
	}
	return complete
}

// Render in ABI order, keeping the law names and report rows in lockstep.
func (a *compositionAttempt) compositionSource(sys *System, plan compositionPlan, selected []compositionHelper, prefix string) ([]byte, []string) {
	state, event := prefix+"State", prefix+"Event"
	var src strings.Builder
	fmt.Fprintf(&src, "package %s\n\n", sys.Package)
	var regions []string
	writers := make(map[string]int, len(sys.Events))
	for i, c := range plan.Components {
		for _, e := range c.Events {
			writers[e] = i
		}
		for _, guarantee := range c.Guarantees {
			region := prefix + "Region" + strconv.Itoa(len(regions))
			regions = append(regions, region)
			fmt.Fprintf(&src, "func %s(%s State) Bool { %s(%s)", region, state, guarantee, state)
			for _, h := range selected {
				if h.Owner == -1 || h.Owner == i {
					src.WriteString(" && ")
					src.WriteString(h.Candidate.Expression(state))
				}
			}
			src.WriteString(" }\n\n")
		}
	}
	var names []string
	law := func(name string, o compositionObligation) {
		names = append(names, name)
		o.Status = "NOT_RUN"
		a.Obligations = append(a.Obligations, o)
		fmt.Fprintf(&src, "law %s", name)
	}
	eventProof := func() {
		fmt.Fprintf(&src, " proof {\n  match %s {\n", event)
		for _, e := range sys.Events {
			fmt.Fprintf(&src, "    %s => refl\n", e)
		}
		src.WriteString("  }\n}\n\n")
		a.Proof.Branches += len(sys.Events)
	}
	n := 0
	for _, c := range plan.Components {
		for _, guarantee := range c.Guarantees {
			region, suffix := regions[n], strconv.Itoa(n)
			n++
			law(prefix+"Base"+suffix, compositionObligation{Kind: "base", Component: c.Name, Predicate: guarantee})
			fmt.Fprintf(&src, "() { %s(initial()) } proof { refl }\n\n", region)
			law(prefix+"Step"+suffix, compositionObligation{Kind: "preservation", Component: c.Name, Predicate: guarantee})
			fmt.Fprintf(&src, "(%s State, %s Event) requires %s(%s)", state, event, region, state)
			for _, assume := range c.Assumes {
				fmt.Fprintf(&src, " && %s(%s)", assume, state)
			}
			fmt.Fprintf(&src, " { %s(step(%s, %s)) }", region, state, event)
			eventProof()
		}
	}
	for i, e := range sys.Events {
		c := plan.Components[writers[e]]
		if len(c.Owns) == len(sys.Fields) {
			continue
		}
		law(prefix+"Frame"+strconv.Itoa(i), compositionObligation{Kind: "frame", Component: c.Name, Event: e})
		fmt.Fprintf(&src, "(%s State) { ", state)
		sep := ""
		for _, f := range sys.Fields {
			if !slices.Contains(c.Owns, f) {
				fmt.Fprintf(&src, "%s(step(%s, %s).%s == %s.%s)", sep, state, e, f, state, f)
				sep = " && "
			}
		}
		src.WriteString(" } proof { refl }\n\n")
	}
	all := strings.Join(regions, "("+state+") && ") + "(" + state + ")"
	law(prefix+"Goal", compositionObligation{Kind: "consequence", Predicate: sys.Target})
	fmt.Fprintf(&src, "(%s State) requires %s { %s(%s) } proof { refl }\n", state, all, sys.Target, state)
	if plan.Effect != "" {
		law(prefix+"Effect", compositionObligation{Kind: "effect", Predicate: plan.Effect})
		fmt.Fprintf(&src, "(%s State, %s Event) requires %s { %s(%s, %s) }", state, event, all, plan.Effect, state, event)
		eventProof()
	}
	return []byte(src.String()), names
}
