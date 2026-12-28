package verification

import (
	"context"
	"errors"
	"fmt"
	"go/format"
	"strings"

	"github.com/reoring/go4t/codegen"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/types"
	"github.com/reoring/go4t/verify"
)

type ExploreRequest struct {
	Program    *types.Program
	Invariant  string
	Limits     verify.Limits
	Replay     *verify.Report // nil means search; an empty event path is a real replay
	Regression bool
}

type Exploration struct {
	verify.Report
	Test []byte // optional regression source for a violating prefix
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
	result := Exploration{Report: report}
	if err == nil && req.Regression && report.Verdict == verify.Counterexample {
		result.Test, err = regression(initial, step, invariant, report.Events, events)
	}
	return result, err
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
