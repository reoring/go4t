package verification

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/verify"
)

func TestSolverModelMustReproduce(t *testing.T) {
	if _, err := exec.LookPath("z3"); err != nil {
		t.Skip("z3 not installed")
	}
	module, err := driver.New()
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	// The bodies disagree, but a broken adapter masks the difference. Even a
	// real SAT model is insufficient evidence about the executable pair.
	pair := comparisonPair{
		original: map[string][]byte{"decision.go": []byte(`package original
func decide(x bool) bool { return x }
func Go4tReference(x bool) bool { return decide(x) }
`)},
		candidate: map[string][]byte{"decision.go": []byte(`package candidate
func decide(x bool) bool { return !x }
func Go4tReference(x bool) bool { return !decide(x) }
`)},
		right: "decide", entry: "Go4tReference",
	}
	if err := module.WritePackage("original", pair.original); err != nil {
		t.Fatal(err)
	}
	if err := module.WritePackage("candidate", pair.candidate); err != nil {
		t.Fatal(err)
	}
	c := Comparison{Function: "decide", Engine: "smt", Timeout: 10 * time.Second}
	r, err := c.run(context.Background(), module, pair)
	if err != nil || r.Verdict != verify.Unknown || r.Reason != "solver witness did not reproduce" {
		t.Fatalf("unconfirmed model: %+v, %v", r, err)
	}
}
