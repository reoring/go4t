package main

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/verify"
)

func propertyCommand(t *testing.T, dir string, verdict verify.Verdict, args ...string) propertyEvidence {
	t.Helper()
	out, diag, status := toolsCommand(t, dir, "", append([]string{"test", "model.gt"}, args...)...)
	var r propertyEvidence
	if err := contract.DecodeStrict([]byte(out), &r); err != nil || r.Verdict != verdict || (status == 0) != (verdict == verify.Tested) {
		t.Fatalf("test %q: exit %d stdout=%s stderr=%s err=%v", args, status, out, diag, err)
	}
	return r
}

func propertyError(t *testing.T, dir, want string, args ...string) {
	t.Helper()
	out, diag, status := toolsCommand(t, dir, "", append([]string{"test", "model.gt"}, args...)...)
	if status == 0 || out != "" || !strings.Contains(diag, want) {
		t.Fatalf("test %q: expected %q, got exit %d stdout=%s stderr=%s", args, want, status, out, diag)
	}
}

func TestPropertyShrinkAndReplay(t *testing.T) {
	dir := toolsModule(t)
	const model = `package orders
//go4t:property within requires eligible
func eligible(n Int, member Bool) Bool { n > 0 && member }
func within(n Int, member Bool) Bool { n < 10 || !member }
`
	file := toolsWrite(t, filepath.Join(dir, "model.gt"), model)
	args := []string{"--property", "within", "--seed", "-17", "--trials", "2"}
	first := propertyCommand(t, dir, verify.Counterexample, args...)
	if first.Fresh != 2 || first.Accepted != 1 || first.Rejected != 1 || first.Seed != -17 || first.Minimal || len(first.Choices) != 2 || first.Choices[0].Value != math.MaxInt64 {
		t.Fatalf("expected rejection then overflow-sized input: %+v", first)
	}
	r := propertyCommand(t, dir, verify.Counterexample, append(args, "--shrink", "--emit-witness", "saved")...)
	if !r.Minimal || r.Probes < 3 || r.Precondition != "eligible" || len(r.Choices) != 2 || r.Choices[0].Value != 10 || r.Choices[1].Value != 0 ||
		r.Failure == nil || r.Failure.Property != "within" || r.Subject != first.Subject || !contract.ValidSHA256(r.Digest) {
		t.Fatalf("expected the smallest eligible failing order (10,true): %+v", r)
	}
	replay := propertyCommand(t, dir, verify.Counterexample, "--replay", "saved")
	if !replay.Replay || replay.Fresh != 0 || replay.Probes != 0 || replay.Minimal || replay.Accepted != 1 || replay.Protocol != r.Protocol ||
		replay.Failure == nil || *replay.Failure != *r.Failure || !reflect.DeepEqual(replay.Choices, r.Choices) {
		t.Fatalf("expected strict replay, not a new campaign: %+v", replay)
	}
	propertyError(t, dir, "existing destination", "--property", "within", "--emit-witness", "saved")
	path := filepath.Join(dir, "saved", "witness.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	toolsWrite(t, file, strings.Replace(model, "n < 10", "n < 11", 1))
	propertyError(t, dir, "stale property witness", "--replay", "saved")
	toolsWrite(t, file, model)
	for _, bad := range []struct{ prefix, want string }{
		{`{"other":0,`, "unknown JSON field"}, {`{"seed":1,`, "duplicate JSON key"}, {`{"seed":null,`, "null"},
	} {
		toolsWrite(t, path, bad.prefix+string(original[1:]))
		propertyError(t, dir, bad.want, "--replay", "saved")
	}
	toolsWrite(t, path, strings.Replace(string(original), `"value":"10"`, `"value":"11"`, 1))
	propertyError(t, dir, "altered property witness", "--replay", "saved")
	// A matching checksum is insufficient: reject a stale suffix before
	// observing the candidate, and a now-passing concrete input afterwards.
	for _, suffix := range []bool{true, false} {
		changed := r.PropertyReport
		changed.Choices = slices.Clone(r.Choices)
		if suffix {
			changed.Choices = append(changed.Choices, r.Choices[0])
		} else {
			changed.Choices[0].Value = 9
		}
		data, err := propertyJSON(changed)
		if err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, path, string(data))
		propertyError(t, dir, "REPLAY_DRIFT", "--replay", "saved")
	}
}

func TestPropertyNestedMirrors(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), `package delivery
type Route = Local | Express deriving Eq
type Item = Item{quantity: Int, route: Route}
type Basket = Basket{owner: String, items: List[Item]}
//go4t:property basket requires nonempty
func nonempty(b Basket) Bool { length(b.items) > 0 }
func basket(b Basket) Bool {
 match b.items {
  Nil => true
  Cons(first, _) => first.route == Local
 }
}
`)
	r := propertyCommand(t, dir, verify.Counterexample, "--property", "basket", "--trials", "4", "--shrink", "--emit-witness", "basket")
	c := r.Choices
	if !r.Minimal || len(c) != 4 || c[0].Kind != "String.length" || c[0].Value != 0 || c[1].Value != 1 ||
		c[2].Kind != "Int" || c[2].Value != 0 || !slices.Equal(c[3].Options, []string{"Local", "Express"}) || c[3].Value != 1 {
		t.Fatalf("expected empty owner, one zero-quantity Express item: %+v", r)
	}
	propertyCommand(t, dir, verify.Counterexample, "--replay", "basket")
}

func TestPropertySignedBits(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), `package readings
//go4t:property signed
func signed(n Int, x Float, label String) Bool { n >= 0 || 1.0 / x > 0.0 || label == "" }
`)
	r := propertyCommand(t, dir, verify.Counterexample, "--property", "signed", "--trials=1", "--emit-witness", "bits")
	c := r.Choices
	if len(c) < 3 || c[0].Kind != "Int" || c[1].Kind != "Float" || c[0].Value != 1<<63 || c[1].Value != 1<<63 || c[2].Value != 4 {
		t.Fatalf("lost MinInt64, negative zero or escaped text: %+v", r)
	}
	propertyCommand(t, dir, verify.Counterexample, "--replay", "bits")
}

func TestPropertyPreconditionsAndOrdinaryTests(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), `package predicates
//go4t:property positive requires eligible
//go4t:property rejected requires none
func eligible(x Int) Bool { x > 0 }
func positive(x Int) Bool { x > 0 }
func none(x Int) Bool { x != x }
func rejected(x Int) Bool { 1 / x == 0 }
func testPlain() Bool { true }
law floatIdentity(x Float) { x == x } proof { sample(3) }
`)
	for _, tc := range []struct {
		name     string
		verdict  verify.Verdict
		accepted int
	}{{"positive", verify.Tested, 2}, {"rejected", verify.Unknown, 0}} {
		r := propertyCommand(t, dir, tc.verdict, "--property", tc.name, "--trials", "5", "--emit-witness", "unused")
		if r.Accepted != tc.accepted || r.Rejected != 5-tc.accepted || r.Fresh != 5 || tc.accepted == 0 && !strings.Contains(r.Reason, "no accepted") {
			t.Fatalf("wrong admissibility counts: %+v", r)
		}
	}
	cut := propertyCommand(t, dir, verify.Bounded, "--property", "positive", "--timeout", "1ns", "--emit-witness", "unused")
	if _, err := os.Stat(filepath.Join(dir, "unused")); !os.IsNotExist(err) || cut.Minimal || cut.Reason == "" {
		t.Fatalf("published without a reproduced failure: %+v (%v)", cut, err)
	}
	out, diag, code := toolsCommand(t, dir, "", "test", "model.gt")
	if code != 0 || !strings.Contains(out, "PASS testPlain") || !strings.Contains(out, "2 passed, 0 failed") {
		t.Fatalf("ordinary tests and sampled laws: %d %s %s", code, out, diag)
	}
}

func TestPropertyZeroDrawReplay(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), "package predicates\n//go4t:property broken\nfunc broken() Bool { false }\n")
	propertyCommand(t, dir, verify.Counterexample, "--property", "broken", "--emit-witness", "empty")
	r := propertyCommand(t, dir, verify.Counterexample, "--replay", "empty")
	if !r.Replay || r.Accepted != 1 || len(r.Choices) != 0 || r.Fresh != 0 {
		t.Fatalf("no strict empty-tape check: %+v", r)
	}
}

func TestPropertyInvalidRequests(t *testing.T) {
	dir := toolsModule(t)
	toolsWrite(t, filepath.Join(dir, "model.gt"), `package bad
//go4t:property badGuard requires valid
//go4t:property wrong
//go4t:property unsupported
//go4t:property polymorphic
func valid(b Bool) Bool { b }
func badGuard(x Int) Bool { x == 1 }
func wrong(x Int) Int { x }
func unsupported(o Option[Int]) Bool { true }
func polymorphic[A](a A) Bool { true }
`)
	for _, tc := range []struct{ args, want string }{
		{"--property=", "empty --property"}, {"--property missing", "missing //go4t:property missing"},
		{"--property wrong", "monomorphic Bool predicate"}, {"--property polymorphic", "monomorphic Bool predicate"},
		{"--property badGuard", "same parameters"}, {"--property unsupported", "unsupported property input"},
		{"--property wrong --trials 0", "--trials"}, {"--property wrong --timeout -1s", "--timeout"},
		{"--property wrong --seed 9223372036854775808", "seed"}, {"--property wrong --seed 1 --seed 2", "more than once"},
		{"--property wrong --emit-witness=", "empty --emit-witness"}, {"--property wrong --shrink=bad", "shrink"},
		{"--property wrong --replay x", "cannot be combined"}, {"--replay=x --shrink=false", "cannot be combined"},
		{"--replay=", "empty --replay"}, {"--replay model.gt", "directory"},
	} {
		propertyError(t, dir, tc.want, strings.Fields(tc.args)...)
	}
	for _, tc := range []struct{ directive, want string }{
		{"//go4t:property p requires", "standalone"}, {"//go4t:property p\n//go4t:property p", "duplicate"},
	} {
		toolsWrite(t, filepath.Join(dir, "model.gt"), "package bad\n"+tc.directive+"\nfunc p() Bool { true }\n")
		propertyError(t, dir, tc.want, "--property", "p")
	}
}
