package replay

import (
	"context"
	"errors"
	"slices"

	"github.com/reoring/go4t/internal/contract"
)

// ShrinkResult contains a private copy of the last accepted path and its
// divergence (the original path and a zero Result if none was accepted).
// Calls includes the initial probe, refused candidates and final replay.
// Only Minimal certifies that no single deletion preserved the difference.
type ShrinkResult struct {
	Path    []string          `json:"path"`
	Calls   int               `json:"calls"`
	Minimal bool              `json:"minimal"`
	Result  ConformanceResult `json:"result"`
}

// Shrink seeks a one-deletion minimum, not necessarily the shortest trace.
// Every probe must preflight the whole path, reset for each legal replay and
// bind its result to the same subject and suite. A probe should capture ctx:
// Shrink checks cancellation before and after each call, not inside it.
// A nonpositive or exhausted call budget, missing evidence or failure to
// reproduce the original difference returns an error and Minimal=false.
func Shrink(ctx context.Context, path []string, run Probe, budget int) (ShrinkResult, error) {
	out := ShrinkResult{Path: slices.Clone(path)}
	if ctx == nil || run == nil {
		return out, errors.New("shrink requires a context and probe")
	}

	// Probe a deletion without exposing the accepted path, even to a probe
	// that retains or overwrites its argument. [0,0) replays the whole path.
	try := func(lo, hi int) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if out.Calls >= budget {
			return false, errors.New("shrink probe budget exhausted")
		}
		candidate := make([]string, len(out.Path)-(hi-lo))
		copy(candidate, out.Path[:lo])
		copy(candidate[lo:], out.Path[hi:])
		out.Calls++
		r, err := run(candidate)
		if stopped := ctx.Err(); stopped != nil {
			return false, stopped
		}
		same := r.Subject == out.Result.Subject && r.SuiteDigest == out.Result.SuiteDigest
		// Conform reports disabled commands as Invalid with a preflight
		// error. Only an attributed deletion may be skipped on that basis.
		if err != nil && (lo == hi || !same || r.Outcome != Invalid ||
			errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			return false, err
		}
		if out.Calls == 1 {
			if !contract.ValidSHA256(r.Subject) || !contract.ValidSHA256(r.SuiteDigest) {
				return false, errors.New("shrink requires subject and suite digests")
			}
		} else if !same {
			return false, errors.New("shrink probe changed subject or suite")
		}
		if r.Prefix < 0 || r.Prefix > len(candidate) || (r.Outcome == Matched && r.Prefix != len(candidate)) {
			return false, errors.New("invalid shrink probe prefix")
		}
		switch r.Outcome {
		case Invalid, Matched:
			return false, nil
		case Diverged:
			if r.Difference.Kind == "" {
				return false, errors.New("missing shrink probe difference")
			}
			if out.Calls > 1 && r.Difference != out.Result.Difference {
				return false, nil
			}
			out.Result = r
			return true, nil
		default:
			return false, errors.New("inconclusive shrink probe")
		}
	}

	if ok, err := try(0, 0); err != nil {
		return out, err
	} else if !ok {
		return out, errors.New("initial shrink path did not diverge")
	}
	// Start with the empty candidate. A successful deletion can enable an
	// earlier one, so restart the sweep even at width one.
	for width := len(out.Path); width > 0; width /= 2 {
		for lo := 0; lo+width <= len(out.Path); {
			hi := lo + width
			ok, err := try(lo, hi)
			if err != nil {
				return out, err
			}
			if ok {
				out.Path = slices.Delete(out.Path, lo, hi)
				lo = 0
			} else {
				lo = hi
			}
		}
	}
	if ok, err := try(0, 0); err != nil {
		return out, err
	} else if !ok {
		return out, errors.New("shrink difference not reproduced on final replay")
	}
	out.Minimal = true
	return out, nil
}
