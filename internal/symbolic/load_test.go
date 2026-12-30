package symbolic

import (
	"context"
	"errors"
	"strings"
	"testing"

	v "github.com/reoring/go4t/verify/symbolic"
)

const loadSource = `package counters
type Event = Tick
type State = {n: Int}
func initial() State { State(0) }
func step(s State, e Event) State { s{n: s.n + 1} }
func safe(s State) Bool { s.n != -1 }
`

func TestLoadClaimIdentity(t *testing.T) {
	const extras = `package counters
func legal(s State, e Event) Bool { s.n < 9 }
func small(s State) Bool { s.n < 10 }
law starts() { safe(initial()) }
`
	req := Request{Files: map[string][]byte{"z.gt": []byte(loadSource), "a.gt": []byte(extras)}, Target: "safe", Allowed: "legal", Tool: "tool"}
	read := func(r Request) *Model {
		t.Helper()
		m, err := load(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	original := read(req)
	if original.ProofFile <= "z.gt" || original.Subject == "" {
		t.Fatalf("proof file %q subject %q", original.ProofFile, original.Subject)
	}
	trial := req
	trial.Files = map[string][]byte{"a.gt": []byte(extras), "z.gt": []byte(loadSource)}
	trial.Predicates, trial.Backend = []string{"small"}, "hybrid"
	if read(trial).Subject != original.Subject {
		t.Fatal("discovery options changed the claim")
	}
	for name, change := range map[string]func(*Request){
		"bytes": func(r *Request) {
			r.Files = map[string][]byte{"z.gt": []byte(loadSource + "\n"), "a.gt": []byte(extras)}
		},
		"file":        func(r *Request) { r.Files = map[string][]byte{"z.gt": []byte(loadSource), "b.gt": []byte(extras)} },
		"restriction": func(r *Request) { r.Allowed = "" },
		"target":      func(r *Request) { r.Target = "small" },
	} {
		r := req
		change(&r)
		if read(r).Subject == original.Subject {
			t.Errorf("unbound %s", name)
		}
	}
}

func TestLoadUnsupportedProfiles(t *testing.T) {
	for _, tc := range []struct{ old, replacement, want string }{
		{"package counters", "package counters\nimport \"elsewhere\"", "imports"},
		{"package counters", "package counters\nextern func run() Bool = \"other\".Run", "extern"},
		{"package counters", "package counters\nlaw sampled(b Bool) { b == b } proof { if b { refl } else { sample(2) } }", "sample"},
		{"package counters", "package counters\nlaw hidden(b Bool) { b == b } proof { match b { true => auto; false => refl } }", "auto"},
		{"Event = Tick", "Event = Tick(Int)", "Event"},
		{"type State = {n: Int}\nfunc initial() State { State(0) }", "type Inner = {b: Bool}\ntype State = {n: Int, extra: Inner}\nfunc initial() State { State(0, Inner(false)) }", "State.extra"},
		{"func initial()", "func initial(b Bool)", "initial() State"},
		{"s.n + 1", "s.n * s.n", "constant operand"},
		{"s.n + 1", "s.n / 2", "operator /"},
		{"s{n: s.n + 1}", "if true { s } else { loop(s) } }\nfunc loop(s State) State { loop(s)", "recursive"},
		{"s.n != -1", "identity(s.n != -1) }\nfunc identity[T](x T) T { x", "generic"},
		{"s.n != -1", "A != B }\ntype Flag = A | B\ninstance Eq[Flag] { eq(a, b) { true }", "custom comparison"},
	} {
		src := strings.Replace(loadSource, tc.old, tc.replacement, 1)
		_, err := load(context.Background(), Request{Files: map[string][]byte{"input.gt": []byte(src)}, Target: "safe"})
		if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: expected unsupported %s, got %v", tc.replacement, tc.want, err)
		}
	}
}

func TestLoadChecksOriginalLawsAndSelectedHelpers(t *testing.T) {
	const extra = `func _private(s State) Bool { true }
func bad(s State) Bool { bad(s) }
func legal(s State, e Event) Bool { bad(s) }
`
	for _, r := range []Request{{Target: "_private"}, {Target: "safe", Allowed: "safe"}, {Target: "safe", Allowed: "legal"}, {Target: "safe", Predicates: []string{"bad"}}} {
		r.Files = map[string][]byte{"model.gt": []byte(loadSource + extra)}
		if _, err := load(context.Background(), r); !errors.Is(err, ErrUnsupported) {
			t.Errorf("accepted target=%s allowed=%s hints=%v: %v", r.Target, r.Allowed, r.Predicates, err)
		}
	}
	bad := loadSource + "law broken() { false }\n"
	_, err := load(context.Background(), Request{Target: "safe", Files: map[string][]byte{"model.gt": []byte(bad)}})
	if err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("ignored failing original law: %v", err)
	}
}

func TestLowerBoundsExpandedDAG(t *testing.T) {
	const suffix = "let n = n + n; "
	double := strings.Repeat(suffix, 64)
	src := strings.Replace(loadSource, "State(0)", "let n = 1; "+double+"State(n)", 1)
	r := Request{Target: "safe", Files: map[string][]byte{"model.gt": []byte(src)}}
	m, err := load(context.Background(), r)
	if err != nil || m.Initial[0] != 0 {
		t.Fatalf("closed wrapping expression: model=%v, err=%v", m, err)
	}
	src = strings.Replace(src, "s{n: s.n + 1}", "let n = s.n; "+double+"State(n)", 1)
	r.Files["model.gt"] = []byte(src)
	if _, err := load(context.Background(), r); !errors.Is(err, v.ErrLimit) {
		t.Fatalf("unbounded expanded transfer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := load(ctx, r); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled load: %v", err)
	}
}
