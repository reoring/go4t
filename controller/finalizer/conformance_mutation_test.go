//go:build conformancepoc

package finalizer_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/reoring/go4t/cmd/go4t/testdata/conformance"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/mutation"
)

// Attribute the independent oracle's diagnostic, not the API's coarser one.
func confFailure(d conformance.Difference) verify.FailureID {
	return verify.FailureID{
		Domain: "conformance", Property: "finalizer.Reconcile", Kind: d.Kind,
		Operation: d.Operation, Field: d.Field, Fault: d.Fault,
	}
}

func confAssessment(subject, protocol string, r conformance.Result) verify.Assessment {
	a := verify.Assessment{Subject: subject, Protocol: protocol, Outcome: verify.Inconclusive}
	if r.Difference != (conformance.Difference{}) {
		a.Failure = confFailure(r.Difference)
	}
	switch r.Outcome {
	case conformance.Matched:
		a.Outcome = verify.Passed
	case conformance.Diverged:
		a.Outcome = verify.Failed
	case conformance.Invalid:
		a.Outcome = verify.Invalid
	}
	return a
}

// Each overlay starts from the real source, removes or changes one guard or
// operation, and runs only the indicated scenario with the original oracle.
// The prefix is checked separately; it is not part of Difference identity.
func confMutations(t *testing.T, baselines map[string]confBaseline, file, pin string) {
	source, err := os.ReadFile("reconciler.go")
	must(t, err)
	original := fmt.Sprintf("%x", sha256.Sum256(source))
	harness, err := os.ReadFile("conformance_mutation_test.go")
	must(t, err)

	// Pin the same fixture sources passed to the child: wire adapter,
	// grouping, independent oracle and API limits, not the generated call.
	fixtures := []string{"reconciler_test.go", "races_test.go", "conformance_test.go", "conformance_api_test.go"}
	h := sha256.New()
	for _, name := range fixtures {
		data, err := os.ReadFile(name)
		must(t, err)
		sum := sha256.Sum256(data)
		h.Write(sum[:])
	}
	common := fmt.Sprintf("suite=%s fixtures=%x scope=reset+grouped-checkpoints", pin, h.Sum(nil))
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
			base := baselines[m.scenario]
			mutant := bytes.Replace(source, []byte(m.from), []byte(m.to), 1)
			build := fmt.Sprintf("%x", sha256.Sum256(mutant))
			protocol := fmt.Sprintf("%s scenario=%s commands=%q", common, m.scenario, confScenarios[m.scenario])
			plan := mutation.Mutation{
				Name: m.name, Baseline: original, Variant: build, Protocol: protocol,
				Expected: []verify.FailureID{confFailure(m.want)},
			}
			want := conformance.Result{Outcome: conformance.Diverged, Prefix: m.prefix, Difference: m.want}

			dir := t.TempDir()
			result := filepath.Join(dir, "result.json")
			// Limit the child to the original fixtures and this scenario.
			child := fmt.Sprintf("\nfunc TestConformanceOverlay(t *testing.T) { confChild(t, %q, %#v, %q, %q, %q, %q) }\n",
				m.scenario, base.states, result, file, pin, build)
			files := map[string][]byte{
				"reconciler.go":                mutant,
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
				"-run=^TestConformanceOverlay$", "-v")
			cmd.Args = append(cmd.Args, fixtures...)
			cmd.Args = append(cmd.Args, "conformance_mutation_test.go")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("overlay execution, not a divergence: %v\n%s", err, out)
			}
			data, err = os.ReadFile(result)
			must(t, err)
			var got conformance.Result
			must(t, json.Unmarshal(data, &got))
			outcome := mutation.Evaluate(plan, confAssessment(original, protocol, base.result), confAssessment(build, protocol, got))
			if got != want {
				t.Errorf("got %+v, want %+v\n%s", got, want, out)
			}
			if outcome != mutation.Caught {
				t.Fatalf("%s: gate %s, independent oracle %+v", m.name, outcome, got)
			}
			t.Logf("%s: %s %+v", m.scenario, outcome, got)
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
