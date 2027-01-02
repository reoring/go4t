package release_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	v1 "example.org/consumer/v1/operator"
	v2 "example.org/consumer/v2/operator"
	v3 "example.org/consumer/v3/operator"
	v4 "example.org/consumer/v4/operator"
	v5 "example.org/consumer/v5/operator"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Reference by string segments, without using a generated Step or IR.
// Within an epoch, a publish following approval wins over later R in the
// legacy versions. A withdrawal always starts a completely new epoch.
func expected(events string, revokeLive bool) string {
	epoch := events[strings.LastIndexByte(events, 'W')+1:]
	segments := strings.Split(epoch, "R")
	if revokeLive {
		segments = segments[len(segments)-1:]
	}
	for _, s := range segments {
		if strings.Contains(s, "AP") {
			return "Live"
		}
	}
	if strings.Contains(segments[len(segments)-1], "A") {
		return "Approved"
	}
	return "Waiting"
}

func traces[S interface{ String() string }](t *testing.T, name, codes string, project func(string) (S, error), count int) {
	t.Helper()
	seen := 0
	var visit func(string)
	visit = func(history string) {
		got, err := project(history)
		must(t, err)
		if want := expected(history, name == "v4"); got.String() != want {
			t.Fatalf("%s %q = %s, want %s", name, history, got.String(), want)
		}
		seen++
		if len(history) < 6 {
			for _, code := range codes {
				visit(history + string(code))
			}
		}
	}
	visit("")
	if seen != count {
		t.Fatalf("%s: checked %d, want %d", name, seen, count)
	}
	t.Logf("%s: %d histories match the independent oracle", name, seen)
}

func TestReleaseHistories(t *testing.T) {
	traces(t, "v1", "AP", v1.Project, 127)
	traces(t, "v2", "APR", v2.Project, 1093)
	traces(t, "v3", "APR", v3.Project, 1093)
	traces(t, "v4", "APR", v4.Project, 1093)
	traces(t, "v5", "APRW", v5.Project, 5461)
}

// Each gate uses a fresh API list while writers are quiescent. A negative
// CLI exit alone is not evidence of incompatibility: check the exact witness.
func gate(t *testing.T, c client.Client, before, after, issue, witness string, affected ...string) {
	t.Helper()
	list := &unstructured.UnstructuredList{}
	g := v1.Object().GroupVersionKind()
	g.Kind += "List"
	list.SetGroupVersionKind(g)
	must(t, c.List(t.Context(), list))
	if len(list.Items) != 3 {
		t.Fatalf("expected three persisted decisions, got %d", len(list.Items))
	}
	data, err := list.MarshalJSON()
	must(t, err)
	name := before + "-to-" + after
	must(t, os.WriteFile(name+".objects.json", data, 0600))
	inputs := map[string]string{"v1": "original", "v2": "revocable", "v3": "keep", "v4": "change", "v5": "release"}
	cmd := exec.CommandContext(t.Context(), os.Getenv("GO4T_TEST_CLI"), "diff",
		"--before", inputs[before]+"/requirements.gt", "--before-binding", before+"/binding.json",
		"--after", inputs[after]+"/requirements.gt", "--after-binding", after+"/binding.json",
		"--before-objects", name+".objects.json", "--json")
	out, err := cmd.Output()
	var exit *exec.ExitError
	if issue == "" && err != nil || issue != "" && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		t.Fatalf("%s: %v %s", name, err, out)
	}
	type problem struct{ Reason, History string }
	var report struct {
		Profile  string
		Backward struct {
			Compatible *bool
			Issues     []problem
			Stored     struct {
				Checked, Incompatible int
				Findings              []struct {
					Namespace, Name string
					Issues          []problem
				}
			}
		}
	}
	must(t, json.Unmarshal(out, &report))
	b := report.Backward
	if report.Profile != "history-api" || b.Compatible == nil || *b.Compatible != (issue == "") || b.Stored.Checked != 3 || b.Stored.Incompatible != len(affected) || bytes.Contains(out, []byte("sha256:")) {
		t.Fatalf("%s invalid gate: %s", name, out)
	}
	if issue == "" && len(b.Issues) != 0 || issue != "" && !slices.Contains(b.Issues, problem{issue, witness}) {
		t.Fatalf("%s unexpected general verdict: %s", name, out)
	}
	var names []string
	for _, f := range b.Stored.Findings {
		if f.Namespace != "default" || len(f.Issues) != 1 || f.Issues[0].Reason != issue || !strings.HasSuffix(f.Issues[0].History, witness) {
			t.Fatalf("wrong stored witness: %+v", f)
		}
		names = append(names, f.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, affected) {
		t.Fatalf("%s affected %v want %v", name, names, affected)
	}
	must(t, os.WriteFile(name+".json", out, 0600))
	t.Logf("%s compatible=%v issue=%s witness=%s affected=%v", name, *b.Compatible, issue, witness, names)
}
