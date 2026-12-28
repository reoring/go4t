package verification

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/reoring/go4t/extract"
	"github.com/reoring/go4t/internal/driver"
	"github.com/reoring/go4t/internal/revisions"
	"github.com/reoring/go4t/verify"
)

type RevisionRequest struct {
	Comparison
	Base, Head, Scope string
}

type RevisionReport struct {
	Directory string `json:"directory"`
	Function  string `json:"function"`
	Engine    string `json:"engine,omitempty"`
	verify.Report
}

// CompareRevisions streams every selected change, including exclusions. A
// mismatch in one function does not make its siblings safe to ignore.
func CompareRevisions(ctx context.Context, req RevisionRequest, emit func(RevisionReport) error) (bool, error) {
	var session extract.Session
	snapshot, err := revisions.Open(req.Base, req.Head, req.Scope, session.Select)
	if err != nil {
		return false, err
	}
	defer snapshot.Close()
	seen, passed := false, true
	for _, change := range snapshot.Changes {
		if req.Function != "" && req.Function != change.Name {
			continue
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		seen = true
		r := RevisionReport{Directory: change.Dir, Function: change.Name}
		if change.Reason != "" {
			r.Verdict, r.Reason = verify.Unsupported, change.Reason
		} else {
			one := req.Comparison
			one.Function = change.Name
			r.Report = one.compareGo(ctx, &session, filepath.Join(snapshot.Before, change.Dir), filepath.Join(snapshot.After, change.Dir))
			r.Engine = one.Engine
		}
		if err := emit(r); err != nil {
			return false, err
		}
		passed = passed && r.Verdict.Success()
	}
	if !seen {
		return false, fmt.Errorf("no changed Go functions in scope %s", req.Scope)
	}
	return passed, nil
}

func (c *Comparison) compareGo(ctx context.Context, session *extract.Session, before, after string) verify.Report {
	module, err := driver.New()
	if err != nil {
		return verify.Report{Verdict: verify.Unknown, Reason: err.Error()}
	}
	defer module.Close()
	original, err := stageGo(module, session, "original", before, c.Function, isolated)
	if err != nil {
		return verify.Report{Verdict: verify.Unsupported, Reason: err.Error()}
	}
	candidate, err := stageGo(module, session, "candidate", after, c.Function, isolated)
	if err != nil {
		return verify.Report{Verdict: verify.Unsupported, Reason: err.Error()}
	}
	report, err := c.run(ctx, module, comparisonPair{original: original.files, candidate: candidate.files, right: c.Function, entry: "Go4tReference"})
	if err != nil {
		return verify.Report{Verdict: verify.Unknown, Reason: err.Error()}
	}
	return report
}
