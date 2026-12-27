package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	runtimefs "github.com/reoring/go4t"
	"github.com/reoring/go4t/internal/revisions"
	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/gosem"
)

type revisionReport struct {
	Directory string `json:"directory"`
	Function  string `json:"function"`
	Engine    string `json:"engine,omitempty"`
	verify.Report
}

// Continue after an unsupported change or a witness: neither means that a
// different function in the same change set is safe to ignore.
func (o verificationOptions) compareRevisions(base, head string) error {
	snapshot, err := revisions.Open(base, head, o.input)
	if err != nil {
		return err
	}
	defer snapshot.Close()
	enc := json.NewEncoder(os.Stdout)
	seen, passed := false, true
	for _, change := range snapshot.Changes {
		if o.function != "" && o.function != change.Name {
			continue
		}
		seen = true
		r := revisionReport{Directory: change.Dir, Function: change.Name}
		if change.Reason != "" {
			r.Verdict, r.Reason = verify.Unsupported, change.Reason
		} else {
			one := o
			one.function = change.Name
			r.Report, r.Engine = one.compareGo(filepath.Join(snapshot.Before, change.Dir), filepath.Join(snapshot.After, change.Dir))
		}
		if err := enc.Encode(r); err != nil {
			return err
		}
		if r.Verdict != verify.Proved && r.Verdict != verify.Exhaustive {
			passed = false
		}
	}
	if !seen {
		return fmt.Errorf("no changed Go functions in scope %s", o.input)
	}
	if !passed {
		return exitStatus(1)
	}
	return nil
}

func (o verificationOptions) compareGo(before, after string) (verify.Report, string) {
	fail := func(v verify.Verdict, err error) (verify.Report, string) {
		return verify.Report{Verdict: v, Reason: err.Error()}, o.engine
	}
	module, err := prepareBuildModule("")
	if err != nil {
		return fail(verify.Unknown, err)
	}
	defer module.close()
	if err := runtimefs.WriteEngines(filepath.Join(module.dir, "go4t")); err != nil {
		return fail(verify.Unknown, err)
	}
	var src [2]map[string][]byte
	for i, dir := range []string{before, after} {
		slot := []string{"original", "candidate"}[i]
		src[i], err = stageGo(module.dir, slot, dir, o.function, nil)
		if err != nil {
			return fail(verify.Unsupported, err)
		}
	}
	if o.engine == "auto" {
		o.engine = "finite"
		if _, err := exec.LookPath("z3"); err == nil {
			if f, err := gosem.Difference(src[0], src[1], o.function, o.function); err == nil {
				o.engine, o.formula = "smt", &f
			}
		}
	}
	o.candidate = "Go4tReference"
	report, err := o.executeVerification(module, o.comparisonDriver(nil), nil, src[0], src[1], o.function)
	if err != nil {
		return fail(verify.Unknown, err)
	}
	return report, o.engine
}
