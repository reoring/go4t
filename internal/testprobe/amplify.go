package testprobe

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Amplify replays a trusted test prefix for each mutation in plan. The Go
// compiler checks the lifted statements in the original package and scopes.
func Amplify(p Package, plan []byte, build Build) (Report, error) {
	parsed, err := parseAmpPlan(plan)
	if err != nil {
		return Report{}, err
	}
	files, err := parsed.overlay(p)
	if err != nil {
		return Report{}, err
	}
	run, err := build(files)
	if err != nil {
		return Report{}, err
	}
	dir, err := os.MkdirTemp("", "go4t-amplify-")
	if err != nil {
		return Report{}, err
	}
	defer os.RemoveAll(dir)
	path, err := filepath.Abs(filepath.Join(dir, "observations.json"))
	if err != nil {
		return Report{}, err
	}
	result, err := run("^TestGo4tAmplify$", "GO4T_AMPLIFY_RESULT="+path)
	if err != nil {
		return Report{}, err
	}
	// TestMain may exit successfully without running a test. Stdout (including
	// test logs that look like observations) is never a completion signal.
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return parsed.judge(nil, result.Passed), nil
	}
	if err != nil {
		return Report{}, err
	}
	defer f.Close()
	limit := 128 * int64(len(parsed.cases))
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return Report{}, err
	}
	var samples []ampObservation
	if int64(len(data)) > limit || json.Unmarshal(data, &samples) != nil || len(samples) != len(parsed.cases) {
		return Report{}, fmt.Errorf("amplify: invalid observation file")
	}
	return parsed.judge(samples, result.Passed), nil
}

type ampObservation struct {
	Code                string
	Deletes             int
	Present, Same, Peer bool
}

type ampEvidence struct {
	Cases      int `json:"cases"`
	Completed  int `json:"completed"`
	Withdraw   int `json:"withdraw"`
	Preserve   int `json:"preserve"`
	Deletes    int `json:"deletes"`
	Violations int `json:"violations"`
}

func (p *ampPlan) judge(samples []ampObservation, passed bool) Report {
	e := ampEvidence{Cases: len(p.cases)}
	var violation, unknown string
	for i, s := range samples {
		e.Deletes += s.Deletes
		bad, missing := "", ""
		switch s.Code {
		case "observed":
			e.Completed++
			if p.cases[i].preserve {
				e.Preserve++
				if !s.Present || !s.Same || s.Deletes != 0 {
					bad = "expected the original target and no delete attempts"
				}
			} else {
				e.Withdraw++
				if s.Present || s.Deletes != 1 {
					bad = "expected target absence and exactly one delete attempt"
				}
			}
			if !s.Peer {
				bad = "peer absent or replaced"
			}
		case "preconditions":
			bad = "delete identity or UID/resourceVersion preconditions differ from the live target"
		case "operation":
			bad = "delete attempted on a different object"
		case "duplicate":
			bad = "multiple delete attempts"
		case "hook":
			missing = "tracked client or object type not observed"
		case "seed":
			missing = "distinct watched objects with stable identities required"
		case "unstable":
			missing = "initial watched objects differ between cases"
		case "before":
			missing = "watched identities unavailable before action"
		case "read":
			missing = "independent readback unavailable"
		case "options":
			missing = "unsupported delete options"
		case "bulk":
			missing = "bulk deletion cannot be attributed to a watched object"
		case "skipped":
			missing = "case skipped"
		default:
			missing = "case did not complete"
		}
		if bad != "" {
			e.Violations++
			if violation == "" {
				violation = fmt.Sprintf("case %d: %s", i+1, bad)
			}
		}
		if missing != "" && unknown == "" {
			unknown = fmt.Sprintf("case %d: %s", i+1, missing)
		}
	}
	switch {
	case violation != "":
		return Report{Verdict: "VIOLATION", Reason: violation, Evidence: e}
	case !passed:
		return Report{Verdict: "TEST_FAILED", Reason: "amplified test failed", Evidence: e}
	case unknown != "":
		return Report{Verdict: "UNKNOWN", Reason: unknown, Evidence: e}
	case e.Completed == 0 || e.Completed != e.Cases:
		return Report{Verdict: "UNKNOWN", Reason: "missing amplified observations", Evidence: e}
	default:
		return Report{Verdict: "TESTED", Evidence: e}
	}
}
