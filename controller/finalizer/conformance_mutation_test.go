//go:build conformancepoc

package finalizer_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/reoring/go4t/cmd/go4t/testdata/conformance"
)

// Each overlay starts from the real source, removes or changes one guard or
// operation, and runs only the indicated scenario with the original oracle.
// The prefix is checked separately; it is not part of Difference identity.
func confMutations(t *testing.T, model map[string][]conformance.State, file, pin string) {
	source, err := os.ReadFile("reconciler.go")
	must(t, err)
	harness, err := os.ReadFile("conformance_mutation_test.go")
	must(t, err)
	for _, m := range []struct {
		name, scenario string
		prefix         int
		want           conformance.Difference
		from, to       string
	}{
		{"missing-uid", "uid", 6,
			conformance.Difference{Kind: "effect", Operation: "Patch", Field: "committed", Fault: "stale-uid"},
			`{"test", "/metadata/uid", p.GetUID()},`, ""},
		{"missing-rv", "rv", 6,
			conformance.Difference{Kind: "effect", Operation: "Patch", Field: "committed", Fault: "stale-rv"},
			`{"test", "/metadata/resourceVersion", p.GetResourceVersion()},`, ""},
		{"trust-errored-receipt", "committed", 11,
			conformance.Difference{Kind: "trace", Operation: "Patch", Field: "unexpected", Fault: "read-error"},
			`state, err := r.Provider.Observe(ctx, key)
		if err != nil {
			return ctrl.Result{}, err
		}`, `state, err := r.Provider.Observe(ctx, key)`},
		{"retry-lost-apply", "committed", 3,
			conformance.Difference{Kind: "trace", Operation: "Apply", Field: "unexpected", Fault: "lost-apply"},
			`return liveResult(r.Provider.Apply(ctx, grant))`, `err = r.Provider.Apply(ctx, grant)
		if err != nil { err = r.Provider.Apply(ctx, grant) }
		return liveResult(err)`},
		{"release-on-ack", "async", 3,
			conformance.Difference{Kind: "trace", Operation: "Patch", Field: "unexpected", Fault: "async-close"},
			`// Even a successful reply is not a receipt.
		return ctrl.Result{RequeueAfter: pollInterval}, nil`, `controllerutil.RemoveFinalizer(p, Name)
		return ctrl.Result{}, patchFinalizers(ctx, r.Client, p)`},
		{"stable-write", "committed", 5,
			conformance.Difference{Kind: "trace", Operation: "Patch", Field: "unexpected", Fault: "stable"},
			`case policy.ActionNoop:
		return ctrl.Result{}, nil`, `case policy.ActionNoop:
		return ctrl.Result{}, patchFinalizers(ctx, r.Client, p)`},
		{"wrong-target", "queued", 6,
			conformance.Difference{Kind: "trace", Operation: "Close", Field: "target", Fault: "close"},
			`r.Provider.Close(ctx, key)`, `r.Provider.Close(ctx, workflow.Key{Owner: key.Owner, Target: "operation-foreign"})`},
		{"missing-wake", "async", 4,
			conformance.Difference{Kind: "result", Operation: "Reconcile", Field: "missing requeue", Fault: "closing"},
			`case policy.ActionWait:
		return ctrl.Result{RequeueAfter: pollInterval}, nil`, `case policy.ActionWait:
		return ctrl.Result{}, nil`},
	} {
		t.Run(m.name, func(t *testing.T) {
			if bytes.Count(source, []byte(m.from)) != 1 {
				t.Fatal("mutation needs exactly one source site")
			}
			dir := t.TempDir()
			result := filepath.Join(dir, "result.json")
			// Limit the child to the original fixtures and this scenario.
			child := fmt.Sprintf("\nfunc TestConformanceOverlay(t *testing.T) { confChild(t, %q, %#v, %q, %q, %q, %q) }\n",
				m.scenario, model[m.scenario], result, file, pin, "mutant-"+m.name)
			files := map[string][]byte{
				"reconciler.go":                bytes.Replace(source, []byte(m.from), []byte(m.to), 1),
				"conformance_mutation_test.go": append(harness, child...),
			}
			replace := make(map[string]string)
			for name, data := range files {
				path, err := filepath.Abs(name)
				must(t, err)
				replace[path] = filepath.Join(dir, name)
				must(t, os.WriteFile(replace[path], data, 0600))
			}
			data, err := json.Marshal(struct{ Replace map[string]string }{replace})
			must(t, err)
			overlay := filepath.Join(dir, "overlay.json")
			must(t, os.WriteFile(overlay, data, 0600))
			cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-tags=conformancepoc", "-overlay="+overlay,
				"-run=^TestConformanceOverlay$", "-v", "reconciler_test.go", "races_test.go", "conformance_test.go", "conformance_api_test.go", "conformance_mutation_test.go")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("overlay execution, not a divergence: %v\n%s", err, out)
			}
			data, err = os.ReadFile(result)
			must(t, err)
			var got conformance.Result
			must(t, json.Unmarshal(data, &got))
			want := conformance.Result{Outcome: conformance.Diverged, Prefix: m.prefix, Difference: m.want}
			if got != want {
				t.Fatalf("got %+v, want %+v\n%s", got, want, out)
			}
			t.Logf("%s: %+v", m.scenario, got)
		})
	}
}

func confChild(t *testing.T, scenario string, row []conformance.State, path, suite, pin, build string) {
	got := confProbe(t, confScenarios[scenario], row)
	viaAPI := confRunAPI(t, suite, pin, build, [][]string{confScenarios[scenario]})
	if string(viaAPI.Outcome) != string(got.Outcome) || viaAPI.Prefix != got.Prefix || viaAPI.Difference.Kind == "" {
		t.Fatalf("comparison disagrees with independent oracle: API=%+v, oracle=%+v", viaAPI, got)
	}
	data, err := json.Marshal(got)
	must(t, err)
	must(t, os.WriteFile(path, data, 0600))
}
