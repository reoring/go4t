package decision

import "math/rand/v2"

// Branch generates a new trial, then strictly replays that trial, not the
// original. Each run must reset its actors and use only Tape.Choose. The
// caller owns comparisons of independently measured results. Any old suffix
// after at is irrelevant: even its ready sets may no longer exist.
func Branch(seed uint64, prefix []Choice, at, alternative int, run func(*Tape) error) ([]Choice, error) {
	if run == nil || at < 0 || at >= len(prefix) || alternative < 0 || alternative >= len(prefix[at].Options) || uint64(alternative) == prefix[at].Value {
		return nil, ErrDrift
	}
	old := Strict(prefix[:at+1])
	suffix := rand.New(rand.NewPCG(seed, 0))
	picks := 0
	gen := Generate(seed, func(site string, options []string) int {
		i := picks
		picks++
		if i > at {
			return suffix.IntN(len(options))
		}
		// Validate even the original value at the branch, before replacing it.
		v, err := old.Choose(site, options)
		if err != nil {
			return -1
		}
		if i == at {
			return alternative
		}
		return v
	})
	execute := func(t *Tape) error {
		err := run(t)
		if end := t.Finish(); err == nil {
			err = end
		}
		return err
	}
	err := execute(gen)
	if end := old.Finish(); err == nil {
		err = end
	}
	if err != nil {
		return nil, err
	}
	choices := gen.Entries()
	if len(choices) != picks { // Input, Bits and explicit Select bypass the policy.
		return nil, ErrDrift
	}
	if err := execute(Strict(choices)); err != nil {
		return nil, err
	}
	return choices, nil
}
