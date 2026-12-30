// Package decision records input and scheduling choices for strict test replay.
// A Tape belongs to one run. It is not a transcript of observed responses.
package decision

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
)

var ErrDrift = errors.New("REPLAY_DRIFT")

// Choice records generated inputs and decisions, never an observed response.
// Options are stable identities, not just the number of ready actors.
type Choice struct {
	Site    string   `json:"site"`
	Kind    string   `json:"kind"`
	Options []string `json:"options,omitempty"`
	Width   int      `json:"width,omitempty"`
	Value   uint64   `json:"value,string"`
}

// Tape never falls back to random generation during replay. Always call
// Finish, even when no choices were requested, to reject a stale suffix.
type Tape struct {
	entries []Choice
	index   int
	rng     *rand.Rand
	pick    func(string, []string) int
	err     error
}

// Generate uses a per-experiment deterministic source. An optional pure policy
// selects among named alternatives. Strict never consults the policy or seed.
func Generate(seed uint64, pick func(string, []string) int) *Tape {
	return &Tape{rng: rand.New(rand.NewPCG(seed, 0x674f3474)), pick: pick}
}

func cloneTape(entries []Choice) []Choice {
	out := slices.Clone(entries)
	for i := range out {
		out[i].Options = slices.Clone(out[i].Options)
	}
	return out
}

// Strict owns its copy; subsequent edits to the input cannot change a run.
func Strict(entries []Choice) *Tape { return &Tape{entries: cloneTape(entries)} }

// Entries returns an independent snapshot. An empty tape encodes as [].
func (t *Tape) Entries() []Choice {
	if len(t.entries) == 0 {
		return []Choice{}
	}
	return cloneTape(t.entries)
}

// UnmarshalJSON distinguishes the valid first alternative from a missing
// field. The wire encodes bits as decimal strings to avoid float rounding.
func (c *Choice) UnmarshalJSON(data []byte) error {
	type wire Choice
	var v struct {
		wire
		Value *uint64 `json:"value,string"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if v.Value == nil {
		return fmt.Errorf("%w: missing choice value", ErrDrift)
	}
	*c = Choice(v.wire)
	c.Value = *v.Value
	return nil
}

func (t *Tape) drift(site string) error {
	if t.err == nil {
		t.err = fmt.Errorf("%w at choice %d (%s)", ErrDrift, t.index, site)
	}
	return t.err
}

// Finish reports the first error or an unconsumed suffix.
func (t *Tape) Finish() error {
	if t.index != len(t.entries) {
		return t.drift("unconsumed")
	}
	return t.err
}

// Choose returns an index in a nonempty, ordered list of distinct stable IDs.
func (t *Tape) Choose(site string, options []string) (int, error) {
	return t.Select(site, options, func() int {
		if t.pick != nil {
			return t.pick(site, slices.Clone(options))
		}
		return t.rng.IntN(len(options))
	})
}

// Select uses gen rather than the default policy for this choice. Both
// methods use the same encoding. Strict replay never calls gen.
func (t *Tape) Select(site string, options []string, gen func() int) (int, error) {
	if len(options) == 0 || site == "" || t.err != nil || (gen == nil && t.rng != nil) {
		return 0, t.drift(site)
	}
	// Most sites have one to three alternatives. Avoid a table in that case.
	if len(options) <= 8 {
		for i, name := range options {
			if name == "" || slices.Contains(options[:i], name) {
				return 0, t.drift(site)
			}
		}
	} else {
		seen := make(map[string]bool, len(options))
		for _, name := range options {
			if name == "" || seen[name] {
				return 0, t.drift(site)
			}
			seen[name] = true
		}
	}
	d := Choice{Site: site, Kind: "choice", Options: options}
	if t.rng != nil {
		d.Value = uint64(gen())
	}
	v, err := t.draw(d)
	return int(v), err
}

// Bits records a raw random draw. Input records an explicit generated bit
// pattern, e.g. an existing sample generator's Float64bits, not a test result.
func (t *Tape) Bits(site string, width int) (uint64, error) {
	return t.Input(site, "bits", width, func() uint64 { return t.rng.Uint64() >> (64 - width) })
}

// Input records up to 64 bits. A strict tape never calls gen.
func (t *Tape) Input(site, kind string, width int, gen func() uint64) (uint64, error) {
	if site == "" || kind == "" || kind == "choice" || width < 1 || width > 64 || t.err != nil || (t.rng != nil && gen == nil) {
		return 0, t.drift(site)
	}
	d := Choice{Site: site, Kind: kind, Width: width}
	if t.rng != nil {
		d.Value = gen()
	}
	return t.draw(d)
}

func (t *Tape) draw(d Choice) (uint64, error) {
	if t.rng == nil {
		if t.index >= len(t.entries) {
			return 0, t.drift(d.Site)
		}
		old := t.entries[t.index]
		if old.Site != d.Site || old.Kind != d.Kind || old.Width != d.Width || !slices.Equal(old.Options, d.Options) {
			return 0, t.drift(d.Site)
		}
		d.Value = old.Value
	}
	if d.Width == 0 && d.Value >= uint64(len(d.Options)) || d.Width > 0 && d.Value>>d.Width != 0 {
		return 0, t.drift(d.Site)
	}
	if t.rng != nil {
		d.Options = slices.Clone(d.Options)
		t.entries = append(t.entries, d)
	}
	t.index++
	return d.Value, nil
}
