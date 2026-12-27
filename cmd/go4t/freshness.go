package main

import (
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

type stabilityResult struct {
	freshness.Obligation
	Law string `json:"law,omitempty"`
	verify.Report
}

type freshnessReport struct {
	verify.Report
	Package     string            `json:"package,omitempty"`
	Function    string            `json:"function,omitempty"`
	Uses        []freshness.Use   `json:"uses,omitempty"`
	Obligations []stabilityResult `json:"obligations,omitempty"`
	Before      *freshnessReport  `json:"before,omitempty"`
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
	check := stabilityCheck{policy: p, timeout: *timeout, cache: make(map[freshness.Obligation]stabilityResult)}
	if *replay != "" {
		if err := check.loadReplay(*replay); err != nil {
			return err
		}
	}
	r := check.analyze(*pkg, *fn)
	if *against != "" {
		prior := check.analyze(*against, *fn)
		r.Before = &prior
		if r.Verdict == verify.Exhaustive && prior.Verdict != verify.Exhaustive && prior.Verdict != verify.Counterexample {
			r.Verdict, r.Reason = verify.Unknown, "could not establish a comparison baseline"
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
		return err
	}
	if r.Verdict != verify.Proved && r.Verdict != verify.Exhaustive {
		return exitStatus(1)
	}
	return nil
}

// A proof depends on the signed predicate and relation, not the call site.
// Share it across branches and both versions, never across policies.
type stabilityCheck struct {
	policy  *freshness.Policy
	timeout time.Duration
	cache   map[freshness.Obligation]stabilityResult
	replay  map[freshness.Obligation][]json.RawMessage
}

func (c *stabilityCheck) loadReplay(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Do not decode int64 observations through float64. Trust neither a
	// verdict nor generated source from a saved report.
	var saved struct {
		Obligations []struct {
			freshness.Obligation
			Inputs []json.RawMessage `json:"inputs"`
		} `json:"obligations"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	c.replay = make(map[freshness.Obligation][]json.RawMessage)
	for _, item := range saved.Obligations {
		if item.Inputs == nil {
			continue
		}
		if len(item.Inputs) != 2 || c.replay[item.Obligation] != nil {
			return errors.New("expected one pair of Worlds per replayed obligation")
		}
		c.replay[item.Obligation] = item.Inputs
	}
	if len(c.replay) == 0 {
		return errors.New("report contains no stability witness")
	}
	return nil
}

func (c *stabilityCheck) analyze(pkg, fn string) freshnessReport {
	r := freshnessReport{Package: pkg, Function: fn}
	obligations := c.policy.Stable
	if pkg == "" {
		r.Verdict = verify.Proved
		r.Checked = uint64(len(obligations))
	} else {
		uses, err := extract.Freshness(pkg, fn, c.policy.Bindings)
		if err != nil {
			r.Verdict, r.Reason = verify.Unsupported, err.Error()
			return r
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
		return r
	}
	if c.replay != nil {
		for o := range c.replay {
			if !slices.Contains(obligations, o) {
				r.Verdict, r.Reason = verify.Unsupported, "saved obligation not present in current check"
				return r
			}
		}
		r.Verdict, r.Checked = verify.Tested, uint64(len(c.replay))
	}
	for _, o := range obligations {
		if c.replay != nil && c.replay[o] == nil {
			continue
		}
		result := c.evaluate(o)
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
	return r
}

func (c *stabilityCheck) evaluate(o freshness.Obligation) stabilityResult {
	if r, ok := c.cache[o]; ok {
		return r
	}
	r := stabilityResult{Obligation: o}
	var proofErr error
	if c.replay == nil {
		r.Law, proofErr = freshness.Prove(c.policy, o)
		if proofErr == nil {
			r.Verdict = verify.Proved
			c.cache[o] = r
			return r
		}
	}
	witness, err := stabilityWitness(c.policy, o, c.replay[o], c.timeout)
	if err != nil {
		witness = verify.Report{Verdict: verify.Unknown, Reason: err.Error()}
	}
	if proofErr != nil && witness.Verdict != verify.Counterexample {
		witness.Reason = fmt.Sprintf("%v; %s", proofErr, witness.Reason)
	}
	r.Report = witness
	c.cache[o] = r
	return r
}
