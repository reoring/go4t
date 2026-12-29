package conformance

import (
	"context"
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/driver"
)

//go:embed refinement/driver.go
var refDriver string

func TestRefinement(t *testing.T) {
	// Use the checkout for the shared Difference and replay.Adapter contracts;
	// all executables, the driver module and the emitted Go stay private.
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	mod := driver.Module{Dir: t.TempDir()}
	manifest := "module go4trun\n\ngo 1.22\n\nrequire github.com/reoring/go4t v0.0.0\nreplace github.com/reoring/go4t => " + strconv.Quote(root) + "\n"
	if err := os.WriteFile(filepath.Join(mod.Dir, "go.mod"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(mod.Dir, "go4t")
	for _, cmd := range []*exec.Cmd{
		exec.Command("go", "build", "-o", cli, "../.."),
		exec.Command(cli, "check", "refinement"),
		exec.Command(cli, "build", "--emit-go", filepath.Join(mod.Dir, "model"), "--package", "model", "refinement"),
	} {
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", cmd.Args, err, out)
		}
	}
	ctx := context.Background()
	if err := mod.Build(ctx, strings.TrimPrefix(refDriver, "//go:build ignore\n\n")); err != nil {
		t.Fatal(err)
	}
	var reports map[string]struct {
		States, Projections, Edges, Stutters, Groups int
		Path                                         []string
		Difference                                   Difference
		Replay, Control                              Result
	}
	if err := mod.RunJSON(ctx, 5*time.Second, nil, &reports); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                                         string
		states, projections, edges, stutters, groups int
	}{
		// Three setup states, four armed CAS combinations and their outcomes.
		{"release", 11, 7, 55, 40, 2},
		// Both gate values and both pending values for each of three modes,
		// plus an active receiver for each of the two pre-stop modes.
		{"worker", 14, 9, 70, 44, 0},
	} {
		r := reports[tc.name]
		if r.Difference != (Difference{}) || r.States != tc.states || r.Projections != tc.projections ||
			r.Edges != tc.edges || r.Stutters != tc.stutters || r.Groups != tc.groups {
			t.Fatalf("%s: incomplete or divergent relation: %+v", tc.name, r)
		}
		t.Logf("%s finite relation: %d detail states, %d projections, %d labeled edges (%d stutters, %d groups)",
			tc.name, r.States, r.Projections, r.Edges, r.Stutters, r.Groups)
	}
	for _, tc := range []struct{ fault, kind, field, path string }{
		{"WrongInitial", "projection", "release", ""},
		{"MissingUID", "projection", "release", "Delete Pass Pass ChangeUID Patch"},
		{"MissingVersion", "projection", "release", "Delete Pass Pass ChangeVersion Patch"},
		{"WrongJoin", "projection", "release", "Delete Pass Pass ChangeUID"},
		{"MissingRead", "observation", "FreshClosed", "Delete Pass Pass"},
		{"ReorderedRead", "observation", "ReadPrimary", "Delete Pass Pass"},
		{"RedundantRead", "cost", "calls", "Delete Pass Pass"},
		{"ExtraPatch", "effect", "TryPatch", "Delete Pass Pass Patch Patch"},
		{"LostSibling", "safety reflection", "release", "Delete Pass Pass Patch"},
		{"LostStop", "projection", "worker", "Send Stop Arrive"},
		{"LostSeal", "projection", "worker", "Send Seal Arrive"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			path := strings.Fields(tc.path)
			op := "initial"
			if len(path) != 0 {
				op = path[len(path)-1]
			}
			diff := Difference{Kind: tc.kind, Field: tc.field, Operation: op}
			r := reports[tc.fault]
			if !slices.Equal(r.Path, path) || r.Difference != diff ||
				r.Replay != (Result{Outcome: Diverged, Difference: diff, Prefix: len(path)}) ||
				r.Control != (Result{Outcome: Matched, Prefix: len(path)}) {
				t.Fatalf("want first difference %+v at %v on mutant only; got %+v", diff, path, r)
			}
			t.Logf("first %s (%s): %v; replay diverged on mutant only", diff.Kind, diff.Field, r.Path)
		})
	}
}
