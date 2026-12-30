package linear

import "context"

// FirstBad checks the full history and, only on a violation, finds the first
// response ordinal at which the recorded prefix is no longer linearizable.
// All searches share limits.Configs. An incomplete search returns Bounded or
// Unknown with no Prefix, even if the full history was already rejected.
func FirstBad[S comparable, Op, Reply any](ctx context.Context, m Model[S, Op, Reply], h []Call[Op, Reply], limits Limits) Result {
	s, full := checkFull(ctx, m, h, limits)
	if full.Outcome != NonLinearizable {
		return full
	}
	return s.firstBad(full)
}

// Share the confirmed full probe and its budget with conflict reduction.
func (s *search[S, Op, Reply]) firstBad(full Result) Result {
	// A legal order projects to any earlier cut by stopping after the last
	// required operation, retaining any earlier pending effects. Since a new
	// invocation alone can be omitted, the last response is a known bad cut.
	lo, hi := 0, len(s.ends)-1
	for lo < hi {
		mid := lo + (hi-lo)/2
		r := s.run(mid + 1)
		switch r.Outcome {
		case Linearizable:
			lo = mid + 1
		case NonLinearizable:
			hi = mid
		default:
			return r
		}
	}
	full.Prefix = *s.calls[s.ends[lo]].Return
	full.Work = s.work
	return full
}
