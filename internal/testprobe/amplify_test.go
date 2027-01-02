package testprobe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const ampTestPlan = `source TestSeed
cut setting.retired
invoke reconcile
client h.store
track fixture hooks *objects.Record
watch record sibling
case retire withdraw
setting.retired = true
case rename preserve
record.Labels = map[string]string{"color": "green"}
update record
`

func TestAmplifyInvalidPlan(t *testing.T) {
	for _, tc := range []struct{ old, replacement string }{
		{"source TestSeed", ""},
		{"source TestSeed", "source TestSeed\nsource TestSeed"},
		{"h.store", "store()"},
		{"*objects.Record", "objects.Record"},
		{"record sibling", "record record"},
		{"case rename preserve", "case retire preserve"},
		{"case rename preserve", "case rename delete"},
		{"case rename preserve", "case _ preserve"},
		{"setting.retired = true", "// mutation omitted"},
		{"setting.retired = true", "setting.retired ="},
		{"setting.retired = true", "h.reconcile(ctx)"},
		{"update record", "update other"},
		{"update record", "update record sibling"},
	} {
		if _, err := parseAmpPlan([]byte(strings.Replace(ampTestPlan, tc.old, tc.replacement, 1))); err == nil {
			t.Errorf("accepted %q in place of %q", tc.replacement, tc.old)
		}
	}
	headers, _, _ := strings.Cut(ampTestPlan, "case retire")
	if _, err := parseAmpPlan([]byte(headers)); err == nil {
		t.Error("accepted plan without cases")
	}
}

func TestAmplifyRejectsAmbiguousReplay(t *testing.T) {
	const action = "check(t, h.reconcile(ctx, setting))"
	const source = `package example
import test "testing"
func TestSeed(t *test.T) {
	h := fixture(t)
	` + action + `
	setting.retired = true
	` + action + `
}
func fixture(t *test.T) *environment {
	hooks := makeHooks(t)
	return newEnvironment(hooks)
}
`
	plan, err := parseAmpPlan([]byte(ampTestPlan))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "seed_test.go")
	pkg := Package{Dir: dir, Name: "example", Files: []string{path}}
	for _, tc := range []struct{ old, replacement, reason string }{
		{"TestSeed", "TestOther", "missing source"},
		{"func fixture", "func fixture() {}\nfunc fixture", "ambiguous"},
		{"hooks :=", "other :=", "hook"},
		{"return newEnvironment", "if nested { hooks := makeHooks(t); use(hooks) }; return newEnvironment", "hook"},
		{"setting.retired = true", "", "cut"},
		{"setting.retired = true", "setting.retired = false; setting.retired = true", "cut"},
		{action, "", "one action"},
		{action, action + "; " + action, "ambiguous"},
		{action, "if enabled { " + action + " }", "conditional"},
		{action, "defer " + action, "conditional"},
		{action, "check(t, other.reconcile(ctx, setting))", "differ"},
	} {
		data := strings.Replace(source, tc.old, tc.replacement, 1)
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := plan.overlay(pkg); err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("replacement %q: want %q error, got %v", tc.replacement, tc.reason, err)
		}
	}
}

func TestAmplifyRelations(t *testing.T) {
	plan, err := parseAmpPlan([]byte(ampTestPlan))
	if err != nil {
		t.Fatal(err)
	}
	removed := ampObservation{Code: "observed", Deletes: 1, Peer: true}
	kept := ampObservation{Code: "observed", Present: true, Same: true, Peer: true}
	for _, tc := range []struct {
		name    string
		samples []ampObservation
		passed  bool
		want    string
	}{
		{"both relations", []ampObservation{removed, kept}, true, "TESTED"},
		{"no tests", nil, true, "UNKNOWN"},
		{"unrun case", []ampObservation{removed, {}}, true, "UNKNOWN"},
		{"skipped case", []ampObservation{removed, {Code: "skipped"}}, true, "UNKNOWN"},
		{"unstable seeds", []ampObservation{{Code: "unstable"}, {Code: "unstable"}}, true, "UNKNOWN"},
		{"unattached interceptor", []ampObservation{removed, {Code: "hook"}}, true, "UNKNOWN"},
		{"custom delete options", []ampObservation{{Code: "options"}, kept}, true, "UNKNOWN"},
		{"setup failure", nil, false, "TEST_FAILED"},
		{"test failure", []ampObservation{removed, kept}, false, "TEST_FAILED"},
		{"missed withdrawal", []ampObservation{kept, kept}, true, "VIOLATION"},
		{"absent without delete", []ampObservation{{Code: "observed", Peer: true}, kept}, true, "VIOLATION"},
		{"duplicate delete", []ampObservation{{Code: "observed", Deletes: 2, Peer: true}, kept}, true, "VIOLATION"},
		{"second attempt after removal", []ampObservation{{Code: "duplicate", Deletes: 2}, kept}, false, "VIOLATION"},
		{"attempted delete", []ampObservation{removed, {Code: "observed", Present: true, Same: true, Peer: true, Deletes: 1}}, true, "VIOLATION"},
		{"replaced target", []ampObservation{removed, {Code: "observed", Present: true, Peer: true}}, true, "VIOLATION"},
		{"lost peer", []ampObservation{{Code: "observed", Deletes: 1}, kept}, true, "VIOLATION"},
		{"wrong key", []ampObservation{{Code: "operation"}, kept}, true, "VIOLATION"},
		{"rejected stale precondition", []ampObservation{{Code: "preconditions"}, kept}, false, "VIOLATION"},
	} {
		if got := plan.judge(tc.samples, tc.passed); got.Verdict != tc.want {
			t.Errorf("%s: want %s, got %+v", tc.name, tc.want, got)
		}
	}
}
