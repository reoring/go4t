package machinesynth

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/reoring/go4t/internal/synth"
)

// Result separates native row proofs in Source, exhaustive selection, and
// product closure on the actual exported Go implementation.
type Result struct {
	Source  []byte
	IR      FiniteIR
	Search  Counts
	History Coverage
}

// FiniteIR is the output-only, two-input machine profile of Finite IR v1.
// Rows contain constructor names, never compiler or Go enum ordinals.
type FiniteIR struct {
	Inputs  [2]string `json:"inputs"`
	Machine struct {
		Initial string `json:"initial"`
	} `json:"machine"`
	Name   string      `json:"name"`
	Result string      `json:"result"`
	Rows   [][3]string `json:"rows"`
	Types  struct {
		Event []string
		State []string
	} `json:"types"`
	Version int `json:"version"`
}

var constructorName = regexp.MustCompile(`^[A-Z][a-zA-Z0-9]*$`)

func (d domains) validateNames() error {
	seen := map[string]bool{"State": true, "Event": true}
	for _, names := range [][]string{d.States, d.Events} {
		for _, name := range names {
			if seen[name] || !constructorName.MatchString(name) {
				return fmt.Errorf("UNSUPPORTED: invalid or duplicate Finite IR v1 constructor %q", name)
			}
			seen[name] = true
		}
	}
	return nil
}

// Synthesize executes a trusted, standalone requirements file. The caller's
// context covers both compilation and exploration. Never return a partial model.
func Synthesize(ctx context.Context, source string) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	o, err := loadOracle(ctx, source)
	if err != nil {
		return nil, fmt.Errorf("history requirements: %w", err)
	}
	selected, counts, err := solve(ctx, o)
	if err != nil {
		return nil, err
	}
	return emitChecked(ctx, o, selected, counts)
}

func emitChecked(ctx context.Context, o *oracle, selected implementation, counts Counts) (*Result, error) {
	ir := o.finiteIR(selected)
	code, err := ir.emit()
	if err != nil {
		return nil, fmt.Errorf("finite step synthesis: %w", err)
	}
	history, err := certify(ctx, o, selected, code)
	if err != nil {
		return nil, fmt.Errorf("emitted machine: %w", err)
	}
	return &Result{Source: code, IR: ir, Search: counts, History: history}, nil
}

func (d domains) finiteIR(selected implementation) FiniteIR {
	ir := FiniteIR{Version: 1, Name: "step", Inputs: [2]string{"State", "Event"}, Result: "State"}
	ir.Types.Event, ir.Types.State = d.Events, d.States
	ir.Machine.Initial = d.States[selected.Initial]
	ir.Rows = make([][3]string, len(selected.Next))
	for i, next := range selected.Next {
		ir.Rows[i] = [3]string{d.States[i/len(d.Events)], d.Events[i%len(d.Events)], d.States[next]}
	}
	return ir
}

func (ir *FiniteIR) emit() ([]byte, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "package core\ntype Event = %s deriving Eq\ntype State = %s deriving Eq\n",
		strings.Join(ir.Types.Event, " | "), strings.Join(ir.Types.State, " | "))
	b.WriteString("synth func step(x0 State, x1 Event) State\n")
	for i, row := range ir.Rows {
		fmt.Fprintf(&b, "law row%d() { step(%s, %s) == %s }\n", i, row[0], row[1], row[2])
	}
	table, err := synth.Analyze(b.String())
	if err != nil {
		return nil, err
	}
	code, err := synth.Emit(table)
	if err != nil {
		return nil, err
	}
	// initial is not a synthesis helper or a consequence of the row laws.
	// Recheck the complete file below, including this independent export.
	return fmt.Appendf(code, "\nfunc initial() State {\n  %s\n}\n", ir.Machine.Initial), nil
}

func certify(ctx context.Context, o *oracle, selected implementation, source []byte) (Coverage, error) {
	got, err := runImplementation(ctx, o.domains, source)
	if err != nil {
		return Coverage{}, err
	}
	if got.Initial != o.Initial {
		return Coverage{}, fmt.Errorf("initial mismatch: got %s, want %s", o.States[got.Initial], o.States[o.Initial])
	}
	for i, want := range selected.Next {
		if next := got.Next[i]; next != want {
			return Coverage{}, fmt.Errorf("step(%s, %s) mismatch: got %s, want %s",
				o.States[i/len(o.Events)], o.Events[i%len(o.Events)], o.States[next], o.States[want])
		}
	}
	return checkHistory(ctx, o, got)
}
