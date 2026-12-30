package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Keep the old detail functions (not their hand projections) as the
// independent source of the CLI inputs. Only adapt their event spelling.
const abstractRelease = `package release
import "refinement"
//go4t:conformance Release
//go4t:observe boundary
//go4t:effects marks
//go4t:reads ReadPrimary FreshOpen FreshClosed
//go4t:cost calls
//go4t:abstraction Exact
//go4t:preserve-invariant safe
//go4t:preserve-conformance Release
//go4t:explain Patch TryPatch RejectPatch

type State = {detail: refinement.Detail}
type Event = Delete | Pass | ChangeUID | ChangeVersion | Patch
type Observation = {held: Bool}
func initial() State { State(refinement.initialDetail()) }
func safe(s State) Bool { refinement.safeDetail(s.detail) }
func boundary(s State) Observation { Observation(s.detail.held) }
func _command(e Event) refinement.Command {
  match e {
    Delete => refinement.Delete
    Pass => refinement.Pass
    ChangeUID => refinement.ChangeUID
    ChangeVersion => refinement.ChangeVersion
    Patch => refinement.Patch
  }
}
func _apply(s State, e Event) (refinement.Detail, refinement.Trace) {
  refinement.detailStep(s.detail, _command(e), refinement.Correct)
}
func step(s State, e Event) State { State(_apply(s, e).0) }
func marks(s State, e Event, n State) List[refinement.Mark] { _apply(s, e).1.marks }
func calls(s State, e Event, n State) Int { _apply(s, e).1.calls }
`

const abstractWorker = `package worker
import "refinement"
//go4t:conformance Worker
//go4t:observe boundary
//go4t:effects marks
//go4t:cost calls

type State = {worker: refinement.Local}
type Event = Wake | Send | Stop | Seal | Arrive
type Observation = {valid: Bool}
func initial() State { State(refinement.initialLocal()) }
func safe(s State) Bool { refinement.safeLocal(s.worker) }
func boundary(s State) Observation { Observation(safe(s)) }
func _input(e Event) refinement.Input {
  match e {
    Wake => refinement.Wake
    Send => refinement.Send
    Stop => refinement.Stop
    Seal => refinement.Seal
    Arrive => refinement.Arrive
  }
}
func _apply(s State, e Event) (refinement.Local, refinement.Trace) {
  refinement.localStep(s.worker, _input(e), refinement.Correct)
}
func step(s State, e Event) State { State(_apply(s, e).0) }
func marks(s State, e Event, n State) List[refinement.Mark] { _apply(s, e).1.marks }
func calls(s State, e Event, n State) Int { _apply(s, e).1.calls }
`

func TestAbstractExistingModels(t *testing.T) {
	dir := toolsModule(t)
	if err := os.Mkdir(filepath.Join(dir, "refinement"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"release.gt", "worker.gt"} {
		b, err := os.ReadFile(filepath.Join("testdata/conformance/refinement", name))
		if err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, filepath.Join(dir, "refinement", name), string(b))
	}
	toolsWrite(t, filepath.Join(dir, "release.gt"), abstractRelease)
	toolsWrite(t, filepath.Join(dir, "worker.gt"), abstractWorker)
	r := abstractCLI(t, dir, "release.gt", "--plan", "Exact", "--predicates", "auto", "--emit-model", "release-result")
	if r.Counts.States != 11 || r.Counts.Classes != 7 || r.Diagnostics == nil || len(r.Diagnostics.Guards) != 1 {
		t.Fatalf("Release: %+v", r)
	}
	guard := r.Diagnostics.Guards[0]
	if guard.Guard != "detail.armed" || guard.UnguardedErrors != 3 || guard.Status != "MATCH" {
		t.Fatalf("Release guard: %+v", guard)
	}
	t.Logf("Release: %+v, %+v", r.Counts, guard)
	w := abstractCLI(t, dir, "worker.gt", "--preserve-invariant", "safe", "--preserve-conformance", "Worker", "--emit-model", "worker-result")
	if w.Counts.States != 14 || w.Counts.Classes != 9 {
		t.Fatal(w.Counts)
	}
	t.Logf("Worker: %+v", w.Counts)
}

func TestAbstractFull(t *testing.T) {
	dir := toolsModule(t)
	root, err := filepath.Abs("../../controller/finalizer/model")
	if err != nil {
		t.Fatal(err)
	}
	r := abstractCLI(t, dir, root, "--preserve-invariant", "safe", "--preserve-progress", "Cleanup", "--preserve-conformance", "Cleanup", "--emit-model", "full", "--predicates", "auto")
	if r.Counts.States != 748 || r.Counts.Classes != 260 || r.Counts.Edges != 3900 || r.Diagnostics == nil {
		t.Fatal(r.Counts)
	}
	matched := false
	for _, v := range r.Diagnostics.Fields {
		if v.Field == "reply" && v.Context == "" && v.Pairs == 296 && v.Split == 0 {
			matched = true
		}
	}
	if !matched {
		t.Fatal("missing reply contrast on reachable states")
	}
	t.Logf("Finalizer Full: %+v", r.Counts)
}
