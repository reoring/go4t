package discovery

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

var (
	validationShape    = errors.New("invalid model or observation dimensions")
	validationZero     = errors.New("zero observation")
	validationMismatch = errors.New("artifact differs from the requested canonical certificate")
)

// The caller supplies the trusted table and observation, never extracted from
// the artifact. Byte identity binds even the initial level and explicit proof
// branches; it deliberately rejects equivalent spellings. It cannot prove truth.
func validate(t *testing.T, m model, c vector, artifact string) error {
	t.Helper()
	if !m.rectangular() || len(c) != len(m.fields) {
		return validationShape
	}
	if !slices.ContainsFunc(c, func(x int64) bool { return x != 0 }) {
		return validationZero
	}
	if artifact != m.certificate(c) {
		return validationMismatch
	}
	if out, status := checkGT(t, artifact); status != 0 {
		return fmt.Errorf("go4t check (exit %d): %s", status, out)
	}
	return nil
}

func TestValidation(t *testing.T) {
	m := requests(false)
	m.start = vector{math.MaxInt64, -1, 0, 0}
	c := vector{1, -1, -1, -1}
	good := m.certificate(c)
	if err := validate(t, m, c, good); err != nil {
		t.Fatal(err)
	}
	t.Logf("accepted %d bytes, %d events, wrapped level %d", len(good), len(m.events), dot(c, m.start))

	fewer := m
	fewer.events, fewer.deltas = m.events[:3], m.deltas[:3]
	rebased := requests(false)
	broken := requests(true)
	broken.start = m.start
	for _, tc := range []struct {
		name       string
		want       model
		artifact   string
		checkAlone bool
	}{
		{"old transition table", broken, good, true},
		{"rebased initial state", m, rebased.certificate(c), true},
		{"omitted event", m, fewer.certificate(c), true},
		// Multiplication by two loses the distinction between levels 0 and 2^63.
		{"weaker observation", m, m.certificate(vector{2, -2, -2, -2}), true},
		{"tautology", m, strings.Replace(good, "measure(step(s, e))", "measure(s)", 1), true},
		{"implicit level proof", m, strings.Replace(good, " proof { refl }", "", 1), true},
		{"missing proof branch", m, strings.Replace(good, m.cases(), fewer.cases(), 1), false},
		{"sampled proof", m, strings.Replace(good, m.cases(), "sample(1)", 1), false},
		{"wrong level", m, strings.Replace(good, "== "+literal(math.MinInt64), "== 0", 1), false},
		{"extra byte", m, good + "\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.checkAlone {
				if out, status := checkGT(t, tc.artifact); status != 0 {
					t.Fatalf("expected checker-valid substitution: %s", out)
				}
				t.Log("check alone accepted")
			}
			if err := validate(t, tc.want, c, tc.artifact); err != validationMismatch {
				t.Fatalf("expected binding rejection, got %v", err)
			}
			t.Log(validationMismatch)
		})
	}

	// Same mutation, now with an exact certificate: only rechecking can reject it.
	err := validate(t, broken, c, broken.certificate(c))
	if err == nil || !strings.Contains(err.Error(), "law conserved: stuck normal forms differ") {
		t.Fatalf("expected failed conservation proof, got %v", err)
	}
	t.Logf("exact mutant rejected: %v", err)
}

func TestValidationInputs(t *testing.T) {
	m := requests(false)
	c := vector{1, -1, -1, -1}
	good := m.certificate(c)
	reject := func(m model, c vector, want error) {
		t.Helper()
		if err := validate(t, m, c, good); err != want {
			t.Fatalf("want %v, got %v", want, err)
		}
	}
	reject(m, vector{0, 0, 0, 0}, validationZero)
	reject(m, c[:3], validationShape)
	short := m
	short.start = m.start[:3]
	reject(short, c, validationShape)
	short = m
	short.deltas = m.deltas[:3]
	reject(short, c, validationShape)
	short.events, short.deltas = nil, nil
	reject(short, c, validationShape)
	// The emitter alone would silently elide a missing trailing zero.
	m.deltas[3] = m.deltas[3][:3]
	reject(m, c, validationShape)
}
