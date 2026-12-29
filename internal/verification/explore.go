package verification

import (
	"context"
	"errors"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/contract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
)

type ExploreRequest struct {
	Program      *types.Program
	Invariant    string
	Limits       verify.Limits
	Replay       *contract.ModelReport // nil means search; an empty event path is a real replay
	Regression   bool
	Contract     *contract.Input
	Tool         string
	SourceDigest string
}

type Exploration struct {
	verify.Report
	Test     []byte // optional regression source for a violating prefix
	Contract *contract.Report
}

func Explore(ctx context.Context, req ExploreRequest) (Exploration, error) {
	if req.Replay != nil && req.Replay.Verdict != verify.Counterexample {
		return Exploration{}, errors.New("expected a COUNTEREXAMPLE report")
	}
	module, err := driver.New()
	if err != nil {
		return Exploration{}, err
	}
	defer module.Close()
	generated, err := generate(module, req.Program)
	if err != nil {
		return Exploration{}, err
	}
	exports := generated.Exports
	events := exports.Variants["Event"]
	if len(events) == 0 || !events[0].Enum {
		return Exploration{}, errors.New("UNSUPPORTED: expected a nullary Event enum")
	}
	initial, err := exports.Function("initial")
	if err != nil {
		return Exploration{}, err
	}
	step, err := exports.Function("step")
	if err != nil {
		return Exploration{}, err
	}
	invariant, err := exports.Function(req.Invariant)
	if err != nil {
		return Exploration{}, err
	}
	alphabet := make([]string, len(events))
	for i, event := range events {
		alphabet[i] = "candidate." + event.Name
	}
	args := fmt.Sprintf("candidate.%s(), []candidate.Event{%s}, candidate.%s, candidate.%s", initial, strings.Join(alphabet, ","), step, invariant)
	var evidence *contract.Report
	var names []string
	if req.Contract != nil {
		names = make([]string, len(events))
		for i, event := range events {
			names[i] = event.Source
		}
		evidence, err = req.modelContract(ctx, module.Dir, names)
		if err != nil {
			return Exploration{}, err
		}
	}
	var call string
	if req.Replay != nil {
		call = fmt.Sprintf("explore.Replay(%s,%#v)", args, req.Replay.Events)
	} else {
		call = fmt.Sprintf("explore.Search(%s,verify.Limits{States:%d,Depth:%d,Timeout:%d})", args, req.Limits.States, req.Limits.Depth, req.Limits.Timeout)
	}
	source := driver.Head + `import "github.com/reoring/go4t/explore"
func main(){
 var result verify.Report = ` + call + `
 if err := json.NewEncoder(os.Stdout).Encode(result); err != nil { panic(err) }
}
`
	if err := module.Build(ctx, source); err != nil {
		return Exploration{}, err
	}
	report, err := module.Run(ctx, req.Limits.Timeout, nil)
	result := Exploration{Report: report, Contract: evidence}
	if err == nil && evidence != nil {
		contract.Evaluate(req.Contract, evidence, report.Verdict)
		if report.Verdict == verify.Counterexample {
			path := append([]string{}, report.Events...)
			trace := &contract.Trace{Mode: "search", Alphabet: names, Events: path, SHA256: contract.TraceDigest(evidence, names, path)}
			evidence.Trace = trace
			if req.Replay != nil {
				trace.Mode = "replay"
				err = contract.ValidatePair(*req.Replay, contract.ModelReport{Report: report, Contract: evidence})
			}
		}
	}
	if err == nil && req.Regression && report.Verdict == verify.Counterexample {
		result.Test, err = regression(initial, step, invariant, report.Events, events)
	}
	return result, err
}

// Search and replay share the same subject. Only their trace mode differs.
// Query the actual toolchain used in the private module, not the compiler's.
func (req ExploreRequest) modelContract(ctx context.Context, dir string, names []string) (*contract.Report, error) {
	if err := req.Contract.ValidateSelectors(names); err != nil {
		return nil, err
	}
	env, err := modelEnvironment(ctx, dir)
	if err != nil {
		return nil, err
	}
	limits := req.Limits
	parts := []string{"go4t-explore-v1", req.Tool, req.SourceDigest, req.Invariant, string(env),
		strconv.Itoa(limits.States), strconv.Itoa(limits.Depth), limits.Timeout.String()}
	r := contract.NewReport(req.Contract, req.Tool, "explore")
	r.SubjectSHA256 = contract.Fingerprint(append(parts, names...)...)
	if req.Replay != nil {
		if err := contract.ValidateSearch(*req.Replay); err != nil {
			return nil, err
		}
		source := req.Replay.Contract
		if source.SubjectSHA256 != r.SubjectSHA256 || source.ContractSHA256 != r.ContractSHA256 ||
			source.Target != req.Invariant || source.Tool != r.Tool || !slices.Equal(source.Trace.Alphabet, names) {
			return nil, errors.New("explore: replay requires the original subject, limits, contract and event alphabet")
		}
	}
	return r, nil
}

func modelEnvironment(ctx context.Context, dir string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", "env", "-json", "GOVERSION", "GOARCH", "GOOS", "GOFLAGS", "CGO_ENABLED",
		"GOEXPERIMENT", "GO386", "GOAMD64", "GOARM", "GOARM64", "GOMIPS", "GOMIPS64", "GOPPC64", "GORISCV64", "GOWASM")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	env, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("model build settings: %w", err)
	}
	if strings.Contains(string(env), "-overlay") || strings.Contains(string(env), "-modfile") {
		return nil, errors.New("model contracts cannot attribute -overlay or -modfile builds")
	}
	return env, nil
}

// A saved test is intentionally red while this counterexample still holds.
func regression(initial, step, invariant string, path []string, alphabet []codegen.ExportVariant) ([]byte, error) {
	names := make(map[string]string, len(alphabet))
	for _, variant := range alphabet {
		names[variant.Source] = variant.Name
	}
	events := make([]string, len(path))
	for i, name := range path {
		if names[name] == "" {
			return nil, fmt.Errorf("unknown event %q", name)
		}
		events[i] = names[name]
	}
	return format.Source([]byte(fmt.Sprintf(`package candidate
import "testing"
func TestInvariantTrace(t *testing.T) {
 s := %[1]s()
 if !%[3]s(s) { t.Fatal("unsafe initial state") }
 for i, e := range []Event{%[4]s} {
  s = %[2]s(s,e)
  if !%[3]s(s) { t.Fatalf("event %%d (%%v): %%+v",i+1,e,s) }
 }
}`, initial, step, invariant, strings.Join(events, ","))))
}
