package machinesynth

import (
	"context"
	"errors"
	"fmt"
	"go/token"
	"strings"
	"time"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
)

// Only observations cross the process boundary. Domains and the choice of
// which functions to observe belong to the checked caller.
type observation struct {
	Initial                     int
	Next                        []int
	Goal, Retain, Safe, Receipt []bool
}

func (r *observation) UnmarshalJSON(data []byte) error {
	// Missing initial is not state zero, and null is not a false predicate.
	type wire observation
	r.Initial = -1
	return contract.DecodeStrict(data, (*wire)(r))
}

func (m *machineModel) execute(ctx context.Context) (observation, error) {
	if err := ctx.Err(); err != nil {
		return observation{}, err
	}
	module, err := driver.New()
	if err != nil {
		return observation{}, err
	}
	defer module.Close()
	if err := module.CheckForeign(m.program); err != nil {
		return observation{}, err
	}
	pkg, err := codegen.GeneratePackage(m.program, "candidate", module.Dir, codegen.Options{})
	if err != nil {
		return observation{}, err
	}
	source, err := m.driver(pkg.Exports)
	if err != nil {
		return observation{}, err
	}
	if err := module.WritePackage("candidate", pkg.Sources); err != nil {
		return observation{}, err
	}
	if err := module.Build(ctx, source); err != nil {
		return observation{}, err
	}
	var r observation
	if err := module.RunJSON(ctx, 30*time.Second, nil, &r); err != nil {
		return observation{}, err
	}
	if err := m.validate(r); err != nil {
		return observation{}, err
	}
	return r, ctx.Err()
}

func (m *machineModel) validate(r observation) error {
	n, width := len(m.States), len(m.Events)
	if r.Initial < 0 || r.Initial >= n {
		return errors.New("missing or invalid initial state")
	}
	if m.emitted {
		if len(r.Next) != n*width || r.Goal != nil || r.Retain != nil || r.Safe != nil || r.Receipt != nil {
			return errors.New("invalid step observations")
		}
		for i, next := range r.Next {
			if next < 0 || next >= n {
				return fmt.Errorf("invalid destination at step row %d", i)
			}
		}
		return nil
	}
	edges := 2 * n * width * n
	if len(r.Goal) != n || len(r.Retain) != n*n || len(r.Safe) != edges || len(r.Receipt) != edges || r.Next != nil {
		return errors.New("invalid history oracle observations")
	}
	return nil
}

func (m *machineModel) driver(exports codegen.ExportTable) (string, error) {
	var b strings.Builder
	b.WriteString(`package main
import (
 "encoding/json"
 "os"
 candidate "go4trun/candidate"
)
func main() {
`)
	seen := make(map[string]bool)
	claim := func(name string) bool {
		if seen[name] || !token.IsIdentifier(name) || !token.IsExported(name) {
			return false
		}
		seen[name] = true
		return true
	}
	for _, role := range m.roles() {
		name := exports.Functions[role.name]
		if !claim(name) {
			return "", fmt.Errorf("invalid or missing Go export for %q", role.name)
		}
		fmt.Fprintf(&b, " %s := candidate.%s\n", role.name, name)
	}
	// Export metadata records source order, not numeric values. Verify the
	// actual named constants and their String methods before calling initial.
	for _, d := range []struct {
		typ, local string
		names      []string
	}{{"State", "states", m.States}, {"Event", "events", m.Events}} {
		variants := exports.Variants[d.typ]
		if len(variants) == 0 || len(variants) != len(d.names) {
			return "", fmt.Errorf("%s mirror does not cover its domain", d.typ)
		}
		fmt.Fprintf(&b, " %s := []candidate.%s{", d.local, d.typ)
		for i, v := range variants {
			if !v.Enum || v.Source != d.names[i] || !claim(v.Name) {
				return "", fmt.Errorf("invalid %s mirror for constructor %q", d.typ, d.names[i])
			}
			fmt.Fprintf(&b, "candidate.%s,", v.Name)
		}
		fmt.Fprintf(&b, `}
 for i, name := range %#v {
  if v := %s[i]; int(v) != i || v.String() != name { panic("invalid %s mirror ordinal or source") }
 }
`, d.names, d.local, d.typ)
	}
	if m.emitted {
		b.WriteString(observeStep)
	} else {
		b.WriteString(observeRequirements)
	}
	b.WriteString(` if err := json.NewEncoder(os.Stdout).Encode(out); err != nil { panic(err) }
}
`)
	return b.String(), nil
}

const observeStep = `
 var out struct { Initial int; Next []int }
 out.Initial = int(initial())
 out.Next = make([]int, 0, len(states)*len(events))
 for _, s := range states {
  for _, e := range events {
   out.Next = append(out.Next, int(step(s, e)))
  }
 }
`

const observeRequirements = `
 var out struct { Initial int; Goal, Retain, Safe, Receipt []bool }
 out.Initial = int(initial())
 n := len(states)
 out.Goal = make([]bool, 0, n)
 out.Retain = make([]bool, 0, n*n)
 for _, s := range states {
  out.Goal = append(out.Goal, goal(s))
  for _, next := range states {
   out.Retain = append(out.Retain, retain(s, next))
  }
 }
 edges := 2*n*len(events)*n
 out.Safe = make([]bool, 0, edges)
 out.Receipt = make([]bool, 0, edges)
 for _, prior := range [...]bool{false, true} {
  for _, s := range states {
   for _, e := range events {
    for _, next := range states {
     out.Safe = append(out.Safe, safe(prior, s, e, next))
     out.Receipt = append(out.Receipt, receipt(prior, s, e, next))
    }
   }
  }
 }
`
