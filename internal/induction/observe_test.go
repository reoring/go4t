package induction

import (
	"context"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/verify"
	engine "github.com/reoring/go4t/verify/induction"
)

func TestObserveDelivery(t *testing.T) {
	data, err := os.ReadFile("../../cmd/go4t/testdata/induction/delivery.gt")
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	observe := func(t *testing.T, model, helper string, automatic bool) engine.Observation {
		t.Helper()
		files := map[string][]byte{"delivery.gt": []byte(model)}
		var candidates []string
		if helper != "" {
			// eventSend collides with the exported constructor EventSend.
			files["helper.gt"] = []byte("package delivery\nfunc eventSend(s State) Bool { " + helper + " }\n")
			candidates = []string{"eventSend"}
		}
		sys, err := Load(files, "safe", candidates, "test")
		if err != nil {
			t.Fatal(err)
		}
		pool, err := engine.Pool(candidates, sys.Fields, automatic)
		if err != nil {
			t.Fatal(err)
		}
		o, err := Observe(context.Background(), sys, pool, Limits{Pairs: 10000, States: 32, Timeout: 30 * time.Second})
		if err != nil || o.Problem != "" || o.Bound != "" {
			t.Fatalf("observation: %+v, %v", o, err)
		}
		return o
	}
	t.Run("unreachable predecessor", func(t *testing.T) {
		o := observe(t, source, "", false)
		before := engine.State{"closed": true, "pending": true, "invalidated": false, "visible": false}
		after := engine.State{"closed": true, "pending": false, "invalidated": false, "visible": true}
		w := o.Witness
		if o.Initial != nil || w == nil || w.Failed != "safe" || w.Event != "Arrive" || !maps.Equal(w.Before, before) || !maps.Equal(w.After, after) {
			t.Fatalf("wrong induction witness: %+v", w)
		}
		if r := o.Reachability; r == nil || r.Verdict != verify.Exhaustive || r.Checked != 6 || r.Events != nil {
			t.Fatalf("one-step failure is not an execution: %+v", r)
		}
	})
	t.Run("broken fence", func(t *testing.T) {
		broken := strings.Replace(source, "invalidated: s.pending", "invalidated: false", 1)
		o := observe(t, broken, "!s.closed || !s.pending || s.invalidated", false)
		if len(o.Dropped) != 1 || o.Dropped[0].ID != "eventSend" || o.Witness == nil || o.Witness.Failed != "safe" {
			t.Fatalf("expected a dropped helper and a safety failure: %+v", o)
		}
		if r := o.Reachability; r == nil || r.Verdict != verify.Counterexample || !slices.Equal(r.Events, []string{"Send", "Fence", "Arrive"}) {
			t.Fatalf("expected the shortest safety trace, not the earlier helper failure: %+v", r)
		}
	})
	t.Run("unsafe initially", func(t *testing.T) {
		broken := strings.Replace(source, "State(false, false, false, false)", "State(true, false, false, true)", 1)
		o := observe(t, broken, "", false)
		if o.Witness != nil || !o.Initial["closed"] || !o.Initial["visible"] {
			t.Fatalf("wrong unsafe initial state: %+v", o)
		}
		if r := o.Reachability; r == nil || r.Verdict != verify.Counterexample || r.Checked != 1 || r.Events == nil || len(r.Events) != 0 {
			t.Fatalf("expected an explicit empty counterexample path: %+v", r)
		}
	})
	t.Run("helper failure alone", func(t *testing.T) {
		model := strings.NewReplacer("invalidated", "oldID", "Reopen", "None").Replace(source)
		o := observe(t, model, "!s.pending", true)
		if o.Reachability != nil || o.Witness != nil || o.Initial != nil || !slices.Equal(o.Kept, []string{"closed && pending => oldID"}) {
			t.Fatalf("expected a strengthened fixed point without exploration: %+v", o)
		}
	})
}

func TestObservationDriverRejectsMismatchedNames(t *testing.T) {
	const model = `package gate

type State = {open: Bool, ready: Bool}
type Event = Start | Stop
func initial() State { State(false, false) }
func step(s State, e Event) State { match e { Start => s{open: true} | Stop => s{open: false} } }
func safe(s State) Bool { !s.open || s.ready }
`
	sys, err := Load(map[string][]byte{"gate.gt": []byte(model)}, "safe", nil, "test")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := codegen.GeneratePackage(sys.Program, "candidate", "", codegen.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*System)
		pool   []engine.Candidate
	}{
		{"event order", func(s *System) { s.Events = []string{"Stop", "Start"} }, nil},
		{"field order", func(s *System) { s.Fields = []string{"ready", "open"} }, nil},
		{"constructor", func(s *System) { s.Constructor = "Wrong" }, nil},
		{"Go instead of source predicate", func(s *System) { s.Target = "Safe" }, nil},
		{"unknown field", nil, []engine.Candidate{{ID: "x", If: []string{"notOpen"}, Then: "ready"}}},
		{"unknown helper", nil, []engine.Candidate{{ID: "x", Function: "missing"}}},
	} {
		changed := *sys
		if tc.change != nil {
			tc.change(&changed)
		}
		if _, err := observationDriver(&changed, tc.pool, pkg.Exports, Limits{}, true); err == nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
}
