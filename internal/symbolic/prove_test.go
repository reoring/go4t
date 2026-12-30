package symbolic

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/reoring/go4t/verify"
	v "github.com/reoring/go4t/verify/symbolic"
)

func TestSymbolicRefinedSimulation(t *testing.T) {
	src, err := os.ReadFile("../../cmd/go4t/testdata/symbolic/reservation/model.gt")
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Files: map[string][]byte{"reservation.gt": src}, Target: "safe", Backend: "native", RequireSimulation: true, Limits: v.DefaultLimits()}
	ctx := context.Background()
	r, err := Prove(ctx, req)
	if err != nil || r.Verdict != verify.Proved || r.Simulation.Verdict != verify.Proved || r.Simulation.Graph == nil || r.Simulation.Tactics == "" {
		t.Fatalf("reservation: %v proof=%+v simulation=%+v reason=%s", err, r.Proof, r.Simulation, r.Reason)
	}
	t.Logf("simulation: classes=%d, predicates=%d, branches=%d, steps=%d", len(r.Simulation.Graph.Blocks), len(r.Simulation.Predicates), r.Proof.Branches, r.Discovery.Work.Steps)
	t.Setenv("PATH", t.TempDir())
	check, err := Recheck(ctx, req, r, r.Proof.Source)
	if err != nil || check.Verdict != verify.Proved || check.Discovery.Work.States != 0 || check.Discovery.Work.Queries != 0 {
		t.Fatalf("rechecking: %v, %+v", err, check)
	}
	tactics := r.Simulation.Tactics
	r.Simulation.Tactics = "\n"
	if _, err := Recheck(ctx, req, r, r.Proof.Source); err == nil {
		t.Fatal("replanned instead of rejecting missing simulation tactics")
	}
	r.Simulation.Tactics = tactics
	r.Simulation.Graph.Rows[0][0] = nil
	if _, err := Recheck(ctx, req, r, r.Proof.Source); err == nil {
		t.Fatal("accepted missing initial successor")
	}
}

func TestSymbolicCoarseDeletionLifts(t *testing.T) {
	// A proved exclusion in two coordinates removes every refinement of
	// just that word and leaves unconstrained high bits untouched.
	for low := range uint64(4) {
		r := restriction{mask: 3, to: low}
		for known := range uint64(16) {
			for val := range uint64(16) {
				if val&^known != 0 {
					continue
				}
				in := v.Cube{Known: known, Value: val}
				got := r.without(nil, in)
				for word := range uint64(16) {
					kept := slices.ContainsFunc(got, func(c v.Cube) bool { return c.Contains(word) })
					if kept != (in.Contains(word) && word&3 != low) {
						t.Fatalf("exclusion %02b on %+v word %04b: %+v", low, in, word, got)
					}
				}
			}
		}
	}
}
