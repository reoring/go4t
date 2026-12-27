package smt

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/verify"
)

func TestSolveZ3(t *testing.T) {
	if _, err := exec.LookPath("z3"); err != nil {
		t.Skip("z3 not installed")
	}
	for _, tc := range []struct {
		name  string
		sorts []string
		term  string
		want  verify.Verdict
		args  []any
	}{
		{"signed wrap", []string{"Bool", bitVec, bitVec},
			`(and x0 (not (bvsgt (bvadd x1 (_ bv1 64)) x1)) (= x2 (bvadd x1 (_ bv1 64))))`,
			verify.Counterexample, []any{true, int64(math.MaxInt64), int64(math.MinInt64)}},
		{"false input", []string{"Bool"}, "(not x0)", verify.Counterexample, []any{false}},
		{"equivalent", []string{bitVec}, "(distinct (bvadd x0 (_ bv1 64)) (bvsub x0 #xffffffffffffffff))", verify.Proved, nil},
		{"constant difference", nil, "true", verify.Counterexample, []any{}},
		{"equal constants", nil, "false", verify.Proved, nil},
		{"non Boolean", []string{bitVec}, "x0", verify.Unknown, nil},
		{"undeclared", nil, "(not x0)", verify.Unknown, nil},
		{"extra assertion", nil, "true) (assert false", verify.Unknown, nil},
		{"wrong width", []string{"(_ BitVec 32)"}, "false", verify.Unknown, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			got := Solve(ctx, verify.Formula{Sorts: tc.sorts, Difference: tc.term})
			if got.Verdict != tc.want || !reflect.DeepEqual(got.Inputs, tc.args) {
				t.Fatalf("got %+v, want %s with inputs %#v", got, tc.want, tc.args)
			}
		})
	}
}

func TestSolveUnavailable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	got := Solve(context.Background(), verify.Formula{Difference: "false"})
	if got.Verdict != verify.Unknown || got.Reason == "" {
		t.Fatalf("missing solver: %+v", got)
	}
}

func TestSolveReplies(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires /bin/sh")
	}
	// Keep the pipe open to receive the request, then report any late error.
	const script = `#!/bin/sh
printf '%s\n' "$REPLY"
while read -r line; do :; done
printf '%s' "$DIAGNOSTIC" >&2
exit "$CODE"
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "z3"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	f := verify.Formula{Sorts: []string{bitVec, "Bool"}, Difference: "x1"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const sat = "sat\n((x0 #xffffffffffffffff) (x1 true))"
	t.Setenv("REPLY", sat)
	t.Setenv("DIAGNOSTIC", "")
	t.Setenv("CODE", "0")
	if got := Solve(ctx, f); got.Verdict != verify.Counterexample || !reflect.DeepEqual(got.Inputs, []any{int64(-1), true}) {
		t.Fatalf("complete model: %+v", got)
	}
	for _, tc := range []struct{ reply, diagnostic, code string }{
		{"unknown", "", "0"},
		{"unsat", "", "1"},
		{"unsat", "solver error", "0"},
		{"unsat\n(error \"failure\")", "", "0"},
		{"(error \"invalid assertion\")\nunsat", "", "0"},
		{sat, "", "1"},
		{sat + "\nunsat", "", "0"},
		{"sat", "", "0"},
		{"sat\n((x0 #xffffffffffffffff))", "", "0"},
		{"sat\n((x0 #xff) (x1 true))", "", "0"},
		{"sat\n((x0 #xffffffffffffffff) (x0 true))", "", "0"},
		{"sat\n((x0 #xffffffffffffffff) (x1 1))", "", "0"},
		{"sat\n((x0 #xffffffffffffffff) (x1 true)", "", "0"},
	} {
		t.Setenv("REPLY", tc.reply)
		t.Setenv("DIAGNOSTIC", tc.diagnostic)
		t.Setenv("CODE", tc.code)
		if got := Solve(ctx, f); got.Verdict != verify.Unknown || got.Reason == "" || got.Inputs != nil {
			t.Errorf("%+v: got %+v", tc, got)
		}
	}
	expired, stop := context.WithDeadline(ctx, time.Unix(0, 0))
	defer stop()
	if got := Solve(expired, f); got.Verdict != verify.Unknown || !strings.Contains(got.Reason, context.DeadlineExceeded.Error()) {
		t.Fatalf("expired deadline: %+v", got)
	}
}

func TestBitVectorEncodings(t *testing.T) {
	text := "((x0 (_ bv18446744073709551615 64)) (x1 #b1" + strings.Repeat("0", 63) + "))"
	got, ok := model(text, []string{bitVec, bitVec})
	if !ok || !reflect.DeepEqual(got, []any{int64(-1), int64(math.MinInt64)}) {
		t.Fatalf("signed witnesses: %#v, ok=%t", got, ok)
	}
}
