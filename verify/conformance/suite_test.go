package conformance

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/reoring/go4t/verify"
)

func TestSuitePinAndStructure(t *testing.T) {
	generate := func() *Suite {
		t.Helper()
		r := Generate(context.Background(), generationModel(), generationID, Limits{Depth: -1})
		if r.Verdict != verify.Exhaustive {
			t.Fatal(r)
		}
		return r.Suite
	}
	s := generate()
	pin := s.Digest
	s.Digest = ""
	data, err := json.Marshal(s)
	if err != nil || pin != fmt.Sprintf("%x", sha256.Sum256(data)) {
		t.Fatalf("unexpected canonical digest: %s (%v)", pin, err)
	}
	s.Digest = pin
	if s.Validate("") == nil || s.Validate(strings.ToUpper(pin)) == nil {
		t.Fatal("accepted missing or noncanonical pin")
	}
	s.Identity.Subject = strings.Repeat("b", 64)
	if s.Validate(pin) == nil {
		t.Fatal("accepted different source under original pin")
	}
	// Re-sign malformed data so digest mismatch cannot mask structural bugs.
	for name, mutate := range map[string]func(*Suite){
		"omitted loop":    func(s *Suite) { s.Paths[1] = s.Paths[0] },
		"unknown event":   func(s *Suite) { s.Paths[1][0] = "Forged" },
		"wrong order":     func(s *Suite) { s.Paths[0], s.Paths[1] = s.Paths[1], s.Paths[0] },
		"duplicate edge":  func(s *Suite) { s.Rows[0].Edges[1].Event = 0 },
		"redirected edge": func(s *Suite) { s.Rows[0].Edges[0].To = 2 },
		"other prefix":    func(s *Suite) { s.Paths[2][0] = "A" },
		"step count":      func(s *Suite) { s.Counts.Steps-- },
		"schema":          func(s *Suite) { s.Rows[2].State = Fields{"other": "2"} },
		"mutable tool":    func(s *Suite) { s.Identity.Tool = "image:latest" },
		"bad contract":    func(s *Suite) { s.Identity.Contract = strings.Repeat("F", 64) },
	} {
		s := generate()
		mutate(s)
		s.Digest = s.digest()
		if s.Validate(s.Digest) == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestGenerateUnsupported(t *testing.T) {
	// An interface, even buried in a comparable record, need not be hashable.
	type state struct{ Keys [1]any }
	m := Model[state]{
		Initial: state{Keys: [1]any{[]int{1}}}, Events: []string{"X"},
		Step:    func(s state, _ int) state { return s },
		Observe: func(state) Fields { return Fields{"x": "ok"} },
	}
	if r := Generate(context.Background(), m, generationID, Limits{}); r.Verdict != verify.Unsupported || r.Suite != nil {
		t.Fatal(r)
	}
	bad := generationModel()
	bad.Events[0] = bad.Events[1]
	if r := Generate(context.Background(), bad, generationID, Limits{Depth: -1}); r.Verdict != verify.Unsupported || r.Suite != nil {
		t.Fatal(r)
	}
}
