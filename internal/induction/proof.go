package induction

import (
	"fmt"
	"slices"
	"strings"

	"github.com/reoring/go4t/ast"
	"github.com/reoring/go4t/format"
	"github.com/reoring/go4t/laws"
	"github.com/reoring/go4t/parser"
	"github.com/reoring/go4t/types"
	engine "github.com/reoring/go4t/verify/induction"
)

// Certify checks one frozen region. Search can change tactics, never the
// statements, the selected candidates or the ordinary checker budgets.
func Certify(sys *System, selected []engine.Candidate, regionID string) Proof {
	c := newCertificate(sys, selected)
	r := Proof{Subject: sys.Subject, Region: regionID, Branches: len(sys.Events)}
	file, program := c.check(c.source(), &r)
	if r.Complete() || r.Base != "PROVED" || r.Preservation == "BOUNDED" || r.Consequence == "BOUNDED" {
		return r
	}
	// Work on the generated, unqualified file only. Each stuck law gets one
	// bounded traversal of the checked model, not a reparse per branch.
	for i, status := range []*string{&r.Preservation, &r.Consequence} {
		if *status == "PROVED" {
			continue
		}
		proof := file.Decls[4+2*i].(*ast.ProofDecl)
		body, branches, failure := laws.SuggestInductiveProof(program, proof.Name, c.field)
		r.Branches += branches
		if failure != nil {
			*status, r.Reason = proofFailure(failure)
			return r
		}
		proof.Body = body
	}
	c.check(format.File(file), &r)
	return r
}

type certificate struct {
	sys      *System
	selected []engine.Candidate
	region   string
	state    string
	event    string
	field    string
	names    [3]string // base, preservation, consequence, in declaration order
}

func newCertificate(sys *System, selected []engine.Candidate) certificate {
	// Reserve the entire private prefix, including every possible pattern
	// binder, against both source spellings and canonical identifiers.
	prefix := "_inv"
	for canonical, source := range sys.Program.ModuleNames {
		for strings.HasPrefix(canonical, prefix) || strings.HasPrefix(source, prefix) {
			prefix += "_"
		}
	}
	return certificate{
		sys: sys, selected: selected, region: prefix + "Region",
		state: prefix + "State", event: prefix + "Event", field: prefix + "Field",
		names: [3]string{prefix + "Base", prefix + "Step", prefix + "Goal"},
	}
}

func (c certificate) source() []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\nfunc %s(%s State) Bool {\n  %s(%s)", c.sys.Package, c.region, c.state, c.sys.Target, c.state)
	for _, candidate := range c.selected {
		b.WriteString(" && ")
		b.WriteString(candidate.Expression(c.state))
	}
	fmt.Fprintf(&b, "\n}\n\nlaw %s() { %s(initial()) } proof { refl }\n\n", c.names[0], c.region)
	fmt.Fprintf(&b, "law %s(%s State, %s Event) requires %s(%s) {\n  %s(step(%s, %s))\n} proof {\n  match %s {\n",
		c.names[1], c.state, c.event, c.region, c.state, c.region, c.state, c.event, c.event)
	for _, event := range c.sys.Events {
		fmt.Fprintf(&b, "    %s => refl\n", event)
	}
	fmt.Fprintf(&b, "  }\n}\n\nlaw %s(%s State) requires %s(%s) { %s(%s) } proof { refl }\n",
		c.names[2], c.state, c.region, c.state, c.sys.Target, c.state)
	return []byte(b.String())
}

// check is the only path that sets Source. Check exactly the bytes returned,
// appended after the authored files in the same order as a directory check.
func (c certificate) check(source []byte, r *Proof) (*ast.File, *types.Program) {
	r.Base, r.Preservation, r.Consequence = "NOT_RUN", "NOT_RUN", "NOT_RUN"
	r.Reason, r.Source = "", nil
	file, err := parser.Parse(string(source))
	if err != nil {
		r.Reason = "parsing certificate: " + err.Error()
		return nil, nil
	}
	file.Name = c.sys.ProofFile
	mods := slices.Clone(c.sys.Modules)
	entry := *mods[len(mods)-1]
	entry.Files = append(slices.Clip(entry.Files), file)
	mods[len(mods)-1] = &entry
	program, err := types.Check(mods)
	if err != nil {
		r.Reason = "checking certificate types: " + err.Error()
		return nil, nil
	}
	if err := c.validate(program); err != nil {
		r.Reason = "invalid certificate: " + err.Error()
		return nil, nil
	}
	independent := map[string]bool{c.names[0]: true, c.names[1]: true, c.names[2]: true}
	r.Checks++
	if c.record(r, program, laws.CheckIndependent(program, independent)) {
		r.Checks++
		if c.record(r, program, laws.CheckProgram(program)) {
			r.Source = source
		}
	}
	return file, program
}

// With explicit, dependency-free tactics every generated law is visited. Map
// checker diagnostics by source span, not by parsing a rendered law name.
func (c certificate) record(r *Proof, p *types.Program, failures []*types.Error) bool {
	r.Base, r.Preservation, r.Consequence = "PROVED", "PROVED", "PROVED"
	statuses := [...]*string{&r.Base, &r.Preservation, &r.Consequence}
	for _, d := range failures {
		status, reason := proofFailure(d)
		if r.Reason == "" || status == "BOUNDED" {
			r.Reason = reason
		}
		found := false
		if d.File == c.sys.ProofFile {
			for i, name := range c.names {
				law := p.Laws[name]
				if law.Decl.Pos.Line <= d.Pos.Line && d.Pos.Line <= law.Proof.Decl.End.Line {
					*statuses[i], found = status, true
					break
				}
			}
		}
		if !found {
			// A failure outside the three claims invalidates the whole view.
			r.Base, r.Preservation, r.Consequence = status, status, status
			return false
		}
	}
	return len(failures) == 0
}

func proofFailure(d *types.Error) (string, string) {
	// Keep counterexample hints from the law checker out of execution evidence.
	reason, _, _ := strings.Cut(d.Msg, "\n")
	if laws.IsFuelFailure(d) {
		return "BOUNDED", reason
	}
	return "UNKNOWN", reason
}
