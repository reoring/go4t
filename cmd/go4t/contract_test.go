package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/nativesynth"
	"github.com/reoring/go4t/replay"
	"github.com/reoring/go4t/verify"
)

func contractReceipt(t *testing.T, dir string, r *contract.Report) string {
	t.Helper()
	claim := r.Dependencies[0]
	const artifact = "observation.txt"
	const observation = "delayed update rejected; old value absent\n"
	toolsWrite(t, filepath.Join(dir, artifact), observation)
	data, err := json.Marshal(contract.Receipt{
		Version: 1, SubjectSHA256: r.SubjectSHA256, ContractSHA256: r.ContractSHA256,
		Assumption: claim.ID, Pins: *claim.Evidence, Outcome: "SUPPORTED",
		Artifact: artifact, ArtifactSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(observation))),
	})
	if err != nil {
		t.Fatal(err)
	}
	return toolsWrite(t, filepath.Join(dir, "receipt.json"), string(data))
}

func TestContractInitialViolation(t *testing.T) {
	dir := toolsModule(t)
	const model = `package delivery
type Event = Drain deriving Debug
func initial() Bool { false }
func step(s Bool, e Event) Bool { true }
func safe(s Bool) Bool { s }
`
	toolsWrite(t, filepath.Join(dir, "unsafe.gt"), model)
	toolsWrite(t, filepath.Join(dir, "input.json"), `{"version":1,"target":"safe","assumptions":[{"id":"boot","statement":"Boot state is safe."}]}`)
	cmd := []string{"explore", "unsafe.gt", "--contract", "input.json"}
	out, diag, code := toolsCommand(t, dir, "", cmd...)
	var source contract.ModelReport
	if code != 1 || contract.DecodeStrict([]byte(out), &source) != nil || contract.ValidateSearch(source) != nil || source.Checked != 1 || source.Contract.Trace.Events == nil || len(source.Contract.Trace.Events) != 0 {
		t.Fatalf("missing initial witness: %s %s", out, diag)
	}
	trace := toolsWrite(t, filepath.Join(dir, "initial.json"), out)
	var confirmed contract.ModelReport
	out, diag, code = toolsCommand(t, dir, "", append(cmd, "--replay", trace)...)
	if code != 1 || contract.DecodeStrict([]byte(out), &confirmed) != nil || contract.ValidatePair(source, confirmed) != nil {
		t.Fatalf("initial witness not replayed: %s %s", out, diag)
	}
	for _, flags := range [][]string{
		{"--contract", "input.json", "--contract", "input.json"},
		{"--receipt", "initial.json"},
		{"--contract="},
	} {
		out, _, code := toolsCommand(t, dir, "", append([]string{"explore", "unsafe.gt"}, flags...)...)
		if code == 0 || out != "" {
			t.Fatalf("invalid contract options ran model: %q: %s", flags, out)
		}
	}
}

func TestContractNativePublication(t *testing.T) {
	dir := nativeFixture(t)
	// A reason is copied directly from the raw input into the returned plan.
	// Its equality to a particular value need not be encoded by the facts.
	const common = `{"version":1,"target":"decide","assumptions":[{"id":"fence","stage":"choose","statement":"reject old grants","evidence":{"test":"TestFence","build":"b1","scope":"local"}}],"projection":[`
	write := func(q string) {
		toolsWrite(t, filepath.Join(dir, "contract.json"), common+`{"id":"reason","stage":"choose","preserve":"`+q+`"}]}`)
	}
	blocked := func(extra ...string) nativesynth.Report {
		t.Helper()
		args := []string{"synth", "rules.gt", "--against", "preview", "--func", "decide", "--emit-go", "blocked", "--contract", "contract.json", "--domain", "domain.json"}
		out, diag, status := toolsCommand(t, dir, "", append(args, extra...)...)
		var r nativesynth.Report
		if status != 1 || json.Unmarshal([]byte(out), &r) != nil || r.Contract == nil || r.Contract.Gate != "BLOCKED" || r.Raw == nil || r.Raw.Verdict != verify.Exhaustive {
			t.Fatalf("expected completed raw comparison but blocked publication: %s %s", out, diag)
		}
		if _, err := os.Stat(filepath.Join(dir, "blocked")); !os.IsNotExist(err) {
			t.Fatalf("unexpected output: %v", err)
		}
		return r
	}
	write(`x.failure == \"offline\"`)
	bad := blocked()
	pr := bad.Contract.Projection[0]
	if bad.Verdict != verify.Counterexample || pr.Verdict != verify.Counterexample || len(pr.Inputs) != 2 || !slices.Equal(pr.Paths, []string{"x.failure"}) {
		t.Fatalf("lost distinction not diagnosed: %+v", bad.Contract)
	}
	write(`x.failure != \"\"`)
	open := blocked()
	if open.Verdict != verify.Exhaustive || open.Contract.Dependencies[0].Status != "OPEN" {
		t.Fatal(open.Contract)
	}
	receipt := contractReceipt(t, dir, open.Contract)
	passed := runNativeTest(t, dir, "rules.gt", "published", verify.Exhaustive, "--contract", "contract.json", "--receipt", receipt)
	if passed.Contract.Gate != "READY" || passed.Contract.Dependencies[0].Status != "SUPPORTED" {
		t.Fatal(passed.Contract)
	}
	toolsWrite(t, filepath.Join(dir, "domain.json"), `{"x.failure":["","offline","other","stale"]}`)
	changed := blocked("--receipt", receipt)
	if changed.Contract.Dependencies[0].Status != "STALE" || changed.Raw.Checked != 8 {
		t.Fatal(changed.Contract)
	}
}

// The receiver owns its generation. Revoking a sender cannot recall a
// previously queued write. No state or step is shared with the .gt model.
type delayedReceiver struct {
	guarded             bool
	generation, pending int
	closed, visible     bool
}

func (r *delayedReceiver) Reset(context.Context) error {
	*r = delayedReceiver{generation: 1, guarded: r.guarded}
	return nil
}

func (r *delayedReceiver) Apply(_ context.Context, event string) error {
	switch event {
	case "queue":
		if !r.closed {
			r.pending = r.generation
		}
	case "close":
		r.closed = true
	case "invalidate":
		if r.closed {
			r.generation++
			r.visible = false
		}
	case "deliver":
		if r.pending != 0 && (!r.guarded || r.pending == r.generation) {
			r.visible = true
		}
		r.pending = 0
	default:
		return fmt.Errorf("unknown event %q", event)
	}
	return nil
}

func (r *delayedReceiver) Observe(context.Context) (bool, error) {
	return r.generation > 1 && r.visible, nil
}

func TestContractExploreToReceiver(t *testing.T) {
	dir := toolsModule(t)
	fixture := func(name string) string {
		data, err := os.ReadFile(filepath.Join("testdata", "contract", name))
		if err != nil {
			t.Fatal(err)
		}
		toolsWrite(t, filepath.Join(dir, name), string(data))
		return string(data)
	}
	model := fixture("write.gt")
	fixture("receiver.json")
	command := []string{"explore", "write.gt", "--contract", "receiver.json"}
	run := func(code int, extra ...string) ([]byte, contract.ModelReport) {
		t.Helper()
		out, diag, status := toolsCommand(t, dir, "", append(command, extra...)...)
		var r contract.ModelReport
		if status != code || json.Unmarshal([]byte(out), &r) != nil || r.Contract == nil {
			t.Fatalf("%s %s (exit %d)", out, diag, status)
		}
		return []byte(out), r
	}
	source, first := run(1)
	if first.Verdict != verify.Counterexample || !slices.Equal(first.Events, []string{"Send", "Revoke", "Fence", "Arrive"}) {
		t.Fatal(first)
	}
	toolsWrite(t, filepath.Join(dir, "trace.json"), string(source))
	confirmed, _ := run(1, "--replay", "trace.json")
	cfg := replay.Config{Test: t.Name(), AdapterBuild: "v1", Predicate: "visible-after-fence", Timeout: time.Second,
		Events: map[string]string{"Send": "queue", "Revoke": "close", "Fence": "invalidate", "Arrive": "deliver"}}
	for _, fixed := range []bool{false, true} {
		cfg.TargetBuild = fmt.Sprintf("guarded-%t", fixed)
		got, err := replay.Run(context.Background(), source, confirmed, cfg, &delayedReceiver{guarded: fixed}, func(unsafe bool) string {
			if unsafe {
				return "safe"
			}
			return ""
		})
		if err != nil || (!fixed && (got.Outcome != replay.Reproduced || got.Prefix != 4)) || (fixed && (got.Outcome != replay.NotReproduced || got.Verdict != verify.Tested)) {
			t.Fatalf("replay: %+v %v", got, err)
		}
	}
	// Changing the model is not replay confirmation. A fresh exploration is
	// required even though the implementation trace no longer fails.
	toolsWrite(t, filepath.Join(dir, "write.gt"), strings.Replace(model, "visible: true", "visible: !s.fenced", 1))
	if out, diag, code := toolsCommand(t, dir, "", append(command, "--replay", "trace.json")...); code == 0 || out != "" || !strings.Contains(diag, "subject") {
		t.Fatalf("accepted stale trace: %s %s", out, diag)
	}
	_, fixed := run(1)
	if fixed.Verdict != verify.Exhaustive || fixed.Contract.Gate != "BLOCKED" || fixed.Contract.Dependencies[0].Status != "OPEN" {
		t.Fatal(fixed.Contract)
	}
	receipt := contractReceipt(t, dir, fixed.Contract)
	_, accepted := run(0, "--receipt", receipt)
	if accepted.Contract.Gate != "READY" || accepted.Verdict != verify.Exhaustive {
		t.Fatal(accepted.Contract)
	}
	_, stale := run(1, "--receipt", receipt, "--states", "1024")
	if stale.Contract.Dependencies[0].Status != "STALE" || stale.Verdict != verify.Exhaustive {
		t.Fatal(stale.Contract)
	}
}
