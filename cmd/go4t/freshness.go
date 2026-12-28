package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/freshness"
	"github.com/reoring/go4t/verify"
)

type freshnessReport struct {
	verify.Report
	Package     string             `json:"package,omitempty"`
	Function    string             `json:"function,omitempty"`
	Uses        []freshness.Use    `json:"uses,omitempty"`
	Obligations []freshness.Result `json:"obligations,omitempty"`
	Before      *freshnessReport   `json:"before,omitempty"`
}

func runFreshness(args []string) error {
	f := flag.NewFlagSet("freshness", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	pkg := f.String("go", "", "Go package or file")
	fn := f.String("func", "", "Go function")
	against := f.String("against", "", "previous Go package")
	replay := f.String("replay", "", "saved counterexample report")
	timeout := f.Duration("timeout", 30*time.Second, "execution timeout per witness search")
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(slices.Clip(args[1:]), args[0])
	}
	if err := f.Parse(args); err != nil {
		return fmt.Errorf("freshness: %w", err)
	}
	if f.NArg() != 1 || *timeout <= 0 || (*pkg == "") != (*fn == "") ||
		(*fn != "" && !freshness.ValidCall(*fn)) || (*against != "" && (*pkg == "" || *replay != "")) {
		return errors.New(usage)
	}
	source, err := os.ReadFile(f.Arg(0))
	if err != nil {
		return err
	}
	p, err := freshness.Parse(string(source))
	if err != nil {
		return fmt.Errorf("%s: %w", f.Arg(0), err)
	}
	var saved freshness.Replay
	if *replay != "" {
		data, err := os.ReadFile(*replay)
		if err != nil {
			return err
		}
		saved, err = freshness.DecodeReplay(data)
		if err != nil {
			return err
		}
	}
	r, current := planFreshness(p, *pkg, *fn, saved)
	var previous []freshness.Obligation
	if *against != "" {
		var prior freshnessReport
		prior, previous = planFreshness(p, *against, *fn, nil)
		r.Before = &prior
	}
	results := p.Check(context.Background(), append(slices.Clip(current), previous...), saved, *timeout)
	r.resolve(current, results)
	if prior := r.Before; prior != nil {
		prior.resolve(previous, results)
		if r.Verdict == verify.Exhaustive && prior.Verdict != verify.Exhaustive && prior.Verdict != verify.Counterexample {
			r.Verdict, r.Reason = verify.Unknown, "could not establish a comparison baseline"
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
		return err
	}
	if !r.Verdict.Success() {
		return exitStatus(1)
	}
	return nil
}

// Gather both scopes before checking the policy, retaining the original
// declaration or first-use order and separate coverage for each version.
func planFreshness(p *freshness.Policy, pkg, fn string, replay freshness.Replay) (freshnessReport, []freshness.Obligation) {
	r := freshnessReport{Package: pkg, Function: fn}
	obligations := p.Stable
	if pkg == "" {
		r.Verdict = verify.Proved
		r.Checked = uint64(len(obligations))
	} else {
		uses, err := extract.Freshness(pkg, fn, p.Bindings)
		if err != nil {
			r.Verdict, r.Reason = verify.Unsupported, err.Error()
			return r, nil
		}
		r.Uses, r.Checked, r.Verdict = uses, uint64(len(uses)), verify.Exhaustive
		obligations = nil
		seen := make(map[freshness.Obligation]bool)
		for _, use := range uses {
			if use.Established == nil {
				r.Verdict = verify.Unknown
				r.Reason = fmt.Sprintf("%s: %s requires a guard establishing %s", use.Consumed.At, use.Consumed.Call, use.Fact)
				continue
			}
			for _, change := range use.Changes {
				o := freshness.Obligation{Fact: use.Fact, Under: change.Under}
				if !seen[o] {
					seen[o] = true
					obligations = append(obligations, o)
				}
			}
		}
	}
	if r.Checked == 0 {
		r.Verdict, r.Reason = verify.Unsupported, "no stability declarations or guarded operations in scope"
		return r, nil
	}
	if replay != nil {
		for o := range replay {
			if !slices.Contains(obligations, o) {
				r.Verdict, r.Reason = verify.Unsupported, "saved obligation not present in current check"
				return r, nil
			}
		}
		r.Verdict, r.Checked = verify.Tested, uint64(len(replay))
	}
	return r, obligations
}

func (r *freshnessReport) resolve(obligations []freshness.Obligation, results map[freshness.Obligation]freshness.Result) {
	for _, o := range obligations {
		result, ok := results[o]
		if !ok { // not selected for replay
			continue
		}
		r.Obligations = append(r.Obligations, result)
		switch result.Verdict {
		case verify.Proved, verify.Tested:
		case verify.Counterexample:
			r.Verdict = verify.Counterexample
			r.Reason = fmt.Sprintf("unstable fact %s under %s; revalidation required", o.Fact, o.Under)
		default:
			if r.Verdict != verify.Counterexample {
				r.Verdict, r.Reason = result.Verdict, result.Reason
			}
		}
	}
}
