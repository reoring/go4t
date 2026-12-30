package lab

import (
	"fmt"
	"testing"
)

func TestExperiments(t *testing.T) {
	t.Run("A-Worker", experimentA)
	t.Run("B-Release", func(t *testing.T) { experimentB(t, refine) })
	t.Run("C-Profiles", func(t *testing.T) { experimentC(t, refine) })
	t.Run("D-Fairness", func(t *testing.T) { experimentD(t, refine) })
	t.Run("F-Controls", experimentF)
}

// Require agreement of three independent results: correspondence from the
// emitted model, pair distinguishability and the behavioral test certificate.
func crossCheck(t *testing.T, s Source) {
	t.Helper()
	p := refine(s.Graph())
	if err := checkExact(s, p); err != nil {
		t.Fatalf("correspondence: %v", err)
	}
	if err := checkPairs(p.Q); err != nil {
		t.Fatalf("pair oracle: %v", err)
	}
	tests := basis(p.Q)
	n := len(p.Q.Labels)
	if len(tests) >= n {
		t.Fatalf("%d tests exceed n-1 for %d classes", len(tests), n)
	}
	if err := checkBasis(p.Q, tests); err != nil {
		t.Fatalf("behavioral certificate: %v", err)
	}
	t.Logf("%d -> %d classes; %d pairs, %d predicate nodes checked", s.States, n, n*(n-1)/2, len(tests))
}

// All compiled fixtures accept every input. Exercise refusal through the
// entire pipeline too. Only the last state refuses Probe; each earlier
// state needs a different number of Next steps to expose that refusal.
func TestRefusalCertificate(t *testing.T) {
	const n = 8
	s := Source{
		Events: []string{"Next", "Probe"}, States: n,
		Label: func(int) Label { return Label{} },
		Step: func(i, e int) Edge {
			if e == 0 {
				return Edge{To: min(i+1, n-1)}
			}
			if i == n-1 {
				return Edge{To: -1}
			}
			return Edge{To: i}
		},
	}
	crossCheck(t, s)
	p := refine(s.Graph())
	// Each primitive test or guarded inverse image distinguishes at
	// most one new boundary in this chain.
	tests := basis(p.Q)
	if len(p.Q.Labels) != n || len(tests) != n-1 {
		t.Fatalf("refusal chain: got %d classes and %d tests", len(p.Q.Labels), len(tests))
	}
	if checkBasis(p.Q, tests[:n-2]) == nil {
		t.Fatal("accepted certificate omitting a required distinction")
	}
}

func TestIndependentChecks(t *testing.T) {
	for _, strict := range []bool{false, true} {
		t.Run(fmt.Sprintf("worker-running-only=%t", strict), func(t *testing.T) {
			s, _ := worker(strict)
			crossCheck(t, s)
		})
	}
	for repairs := range 3 {
		t.Run(fmt.Sprintf("release-repairs=%d", repairs), func(t *testing.T) {
			s, _ := release(repairs)
			crossCheck(t, s)
		})
	}
	for _, tc := range profileContracts {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := finalizer(tc.mask)
			crossCheck(t, s)
		})
	}
}
