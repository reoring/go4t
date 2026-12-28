package verification

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/native"
	"github.com/reoring/go4t/verify"
)

func TestCompareRaw(t *testing.T) {
	dir, tmp := t.TempDir(), t.TempDir()
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "-tags=enabled")
	t.Setenv("TMPDIR", tmp)
	t.Setenv("GO4T_SKIP_TEST_MAIN", "")
	files := map[string]string{
		"go.mod": "module example.org/decision\n\ngo 1.22\n",
		"labels/labels.go": `package labels
type Reason string
const None Reason = ""
`,
		"input.go": `package decision
import reason "example.org/decision/labels"
type pending bool
type observation struct { waiting pending; failure reason.Reason; ticket int64 }
type plan struct { publish bool; reason reason.Reason; pin int64 }
const go4tRawReference1 = false
`,
		"decision.go": `//go:build enabled

package decision
import old "example.org/decision/labels"

func originalPayload(in observation) plan { return plan{false, in.failure, in.ticket} }
func decide(in observation) plan {
	if in.failure != old.None { return originalPayload(in) }
	if in.waiting { return plan{false, "waiting", 0} }
	return plan{true, old.None, 0}
}
`,
		"other.go": "//go:build !enabled\n\npackage decision\nfunc decide(in observation) plan { return plan{} }\n",
		"existing_test.go": `package decision
import ("os"; "testing")
func (v *pending) UnmarshalJSON([]byte) error { *v = false; return nil }
func TestUnrelated(t *testing.T) { t.Fatal("ran unrelated test") }
func TestMain(m *testing.M) {
	if err := os.WriteFile("run.marker", nil, 0600); err != nil { panic(err) }
	if os.Getenv("GO4T_SKIP_TEST_MAIN") != "" {
		os.Stdout.WriteString("{\"verdict\":\"EXHAUSTIVE\",\"checked\":12,\"covered\":{\"prior\":2,\"choose\":4}}\n")
		os.Exit(0)
	}
	os.Exit(m.Run())
}
`,
	}
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var session extract.Session
	ref, err := session.NativeReference(dir, "decide")
	if err != nil {
		t.Fatal(err)
	}
	plan := &native.Plan{
		Ref: ref, InputType: "observation", OutputType: "plan",
		Imports: map[string]string{"old": "example.org/decision/labels"},
		Stages: []native.Stage{
			{Alias: "prior", Target: "failed", Result: "Bool", Axes: []string{"error"}, Facts: []native.Expr{{Text: "x.failure != old.None"}}},
			{Alias: "choose", Target: "choose", Axes: []string{"failed", "waiting"}, Facts: []native.Expr{{From: true}, {}}},
		},
	}
	const max = "9223372036854775807"
	domain := native.Domain{Expected: 12, Axes: []native.Axis{
		{Path: "x.waiting", Values: []json.RawMessage{[]byte("false"), []byte("true")}},
		{Path: "x.failure", Values: []json.RawMessage{[]byte(`""`), []byte(`"bad\n"`), []byte(`"other"`)}},
		{Path: "x.ticket", Values: []json.RawMessage{[]byte(max), []byte("-1")}},
	}}
	const source = `package decision
import label "example.org/decision/labels"
func failureCore(b bool) bool { return b }
func chooseCore(failed, waiting bool) string {
	if failed { return "Fail" }; if waiting { return "Wait" }; return "Publish"
}
func decide(x observation) plan {
	switch chooseCore(failureCore(x.failure != label.None), bool(x.waiting)) {
	case "Fail": return plan{false, x.failure, x.ticket}
	case "Wait": return plan{false, "waiting", 0}
	default: return plan{true, label.None, 0}
	}
}
`
	compare := func(ctx context.Context, src string) (native.RawEvidence, error) {
		return CompareRaw(ctx, plan, domain, native.Candidate{Source: []byte(src), Cores: []string{"failureCore", "chooseCore"}})
	}
	ctx := context.Background()
	good, err := compare(ctx, source)
	if err != nil || good.Verdict != verify.Exhaustive || good.Checked != 12 || good.Covered["prior"] != 2 || good.Covered["choose"] != 4 {
		t.Fatalf("raw product: %+v, %v", good, err)
	}
	wrong, err := compare(ctx, strings.Replace(source, "true, label.None", "false, label.None", 1))
	if err != nil || wrong.Verdict != verify.Counterexample || wrong.Checked != 1 || wrong.Want.(map[string]any)["publish"] != true || wrong.Got.(map[string]any)["publish"] != false {
		t.Fatalf("wrong action: %+v, %v", wrong, err)
	}
	lost, err := compare(ctx, strings.Replace(source, "x.failure, x.ticket", "label.None, x.ticket", 1))
	if err != nil || lost.Verdict != verify.Counterexample || lost.Checked != 3 || lost.Covered["prior"] != 2 || lost.Covered["choose"] != 2 {
		t.Fatalf("first payload mismatch: %+v, %v", lost, err)
	}
	if !reflect.DeepEqual(lost.Inputs, []any{map[string]any{"waiting": false, "failure": "bad\n", "ticket": json.Number(max)}}) ||
		!reflect.DeepEqual(lost.Want, map[string]any{"publish": false, "reason": "bad\n", "pin": json.Number(max)}) ||
		!reflect.DeepEqual(lost.Got, map[string]any{"publish": false, "reason": "", "pin": json.Number(max)}) ||
		!reflect.DeepEqual(lost.Facts, map[string]map[string]bool{"prior": {"error": true}, "choose": {"failed": true, "waiting": false}}) {
		t.Fatalf("lossy witness: %+v", lost)
	}
	t.Setenv("GO4T_SKIP_TEST_MAIN", "1")
	if r, err := compare(ctx, source); err == nil || !strings.Contains(err.Error(), "missing native raw comparison evidence") || r.Verdict.Success() {
		t.Fatalf("accepted skipped test: %+v, %v", r, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if r, err := compare(canceled, source); !errors.Is(err, context.Canceled) || r.Verdict.Success() {
		t.Fatalf("canceled raw gate: %+v, %v", r, err)
	}
	if err := fs.WalkDir(os.DirFS(dir), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(filepath.Join(dir, path))
		if original, ok := files[path]; !ok || original != string(data) {
			t.Errorf("unexpected package write to %s", path)
		}
		delete(files, path)
		return err
	}); err != nil || len(files) != 0 {
		t.Fatalf("source files missing: %v, %v", files, err)
	}
	if residue, err := filepath.Glob(filepath.Join(tmp, "go4t-raw-*")); err != nil || len(residue) != 0 {
		t.Fatalf("private raw workspace left behind: %v, %v", residue, err)
	}
}

func TestCompareRawScalarLosslessWitness(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "")
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.org/scalar\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const original = `package scalar
type revision uint64
func decide(r revision) string { if r == 0 { return "" }; return "\xff" }
`
	if err := os.WriteFile(filepath.Join(dir, "scalar.go"), []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	var session extract.Session
	ref, err := session.NativeReference(dir, "decide")
	if err != nil {
		t.Fatal(err)
	}
	plan := &native.Plan{
		Ref: ref, InputType: "revision", OutputType: "string",
		Stages: []native.Stage{{Alias: "choose", Axes: []string{"known"}, Facts: []native.Expr{{Text: "x != 0"}}}},
	}
	const max = "18446744073709551615"
	domain := native.Domain{Expected: 2, Axes: []native.Axis{
		{Path: "x", Values: []json.RawMessage{[]byte("0"), []byte(max)}},
	}}
	const source = `package scalar
func chooseCore(known bool) bool { return known }
func decide(x revision) string { if chooseCore(x != 0) { return "\xfe" }; return "" }
`
	r, err := CompareRaw(context.Background(), plan, domain, native.Candidate{Source: []byte(source), Cores: []string{"chooseCore"}})
	if err != nil || r.Verdict != verify.Counterexample || r.Checked != 2 || r.Covered["choose"] != 2 ||
		!reflect.DeepEqual(r.Inputs, []any{json.Number(max)}) || !r.Facts["choose"]["known"] ||
		!reflect.DeepEqual(r.Want, map[string]any{"$bytes": "/w=="}) || !reflect.DeepEqual(r.Got, map[string]any{"$bytes": "/g=="}) {
		t.Fatalf("distinct byte strings must not collapse to a replacement rune: %+v, %v", r, err)
	}
}
func TestRawEvidenceRejectsIncompleteTraversal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "evidence")
	stages := []native.Stage{{Alias: "choose", Axes: []string{"failed"}}}
	const complete = `{"verdict":"EXHAUSTIVE","checked":3,"covered":{"choose":2}}`
	for _, bad := range []string{
		complete + complete,
		`{"verdict":"EXHAUSTIVE","checked":2,"covered":{"choose":2}}`,
		`{"verdict":"EXHAUSTIVE","checked":3,"covered":{"choose":3}}`,
		`{"verdict":"EXHAUSTIVE","checked":3}`,
		`{"verdict":"COUNTEREXAMPLE","checked":1,"covered":{"choose":1}}`,
	} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if r, err := rawEvidence(path, stages, 3); err == nil || r.Verdict.Success() {
			t.Errorf("accepted %s: %+v, %v", bad, r, err)
		}
	}
}
