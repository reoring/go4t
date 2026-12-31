// Package guidance retains bounded exploratory inputs separately from pinned
// regression data. Feedback can prioritize a trial, never certify its outcome.
package guidance

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/reoring/go4t/verify/decision"
)

// Feedback contains activations and signed extrema observed on a single run.
// Names must come from a fixed finite plan; never use runtime values as sites.
type Feedback struct {
	Sites []string         `json:"sites,omitempty"`
	Max   map[string]int64 `json:"max,omitempty"`
	Min   map[string]int64 `json:"min,omitempty"`
}

// Example links one trial's choices to its own observations.
type Example struct {
	Witness  decision.Witness `json:"witness"`
	Feedback Feedback         `json:"feedback"`
}

// Corpus belongs to one campaign. Only improving exploration inputs rotate
// out; the per-name records and explicitly pinned regressions do not.
type Corpus struct {
	subject, protocol string
	limit, head, next int
	queue             []guideEntry
	hits              map[string]bool
	high, low         map[string]int64
	pinned            map[string]*decision.Tape
}

type guideEntry struct {
	tape     *decision.Tape
	feedback Feedback
}

func NewCorpus(subject, protocol string, limit int) *Corpus {
	return &Corpus{
		subject: subject, protocol: protocol, limit: limit,
		hits: make(map[string]bool), high: make(map[string]int64), low: make(map[string]int64),
		pinned: make(map[string]*decision.Tape),
	}
}

func guideFeedback(f Feedback) Feedback {
	return Feedback{Sites: slices.Clone(f.Sites), Max: maps.Clone(f.Max), Min: maps.Clone(f.Min)}
}

// Offer remembers first hits and strict records, not a combined score or
// verdict. Validate the whole observation before changing any record.
func (c *Corpus) Offer(e Example) (improved bool, err error) {
	if c.limit <= 0 {
		return false, errors.New("nonpositive exploration limit")
	}
	if err := e.Witness.Validate(c.subject, c.protocol); err != nil {
		return false, err
	}
	f := e.Feedback
	for _, name := range f.Sites {
		if strings.TrimSpace(name) == "" {
			return false, errors.New("empty feedback site")
		}
	}
	for _, scores := range []map[string]int64{f.Max, f.Min} {
		for name := range scores {
			if strings.TrimSpace(name) == "" {
				return false, errors.New("empty feedback metric")
			}
		}
	}
	for _, name := range f.Sites {
		if !c.hits[name] {
			c.hits[name], improved = true, true
		}
	}
	for name, value := range f.Max {
		if best, ok := c.high[name]; !ok || value > best {
			c.high[name], improved = value, true
		}
	}
	for name, value := range f.Min {
		if best, ok := c.low[name]; !ok || value < best {
			c.low[name], improved = value, true
		}
	}
	if !improved {
		return false, nil
	}
	entry := guideEntry{decision.Strict(e.Witness.Choices), guideFeedback(f)}
	if len(c.queue) < c.limit {
		c.queue = append(c.queue, entry)
	} else {
		evicted := c.head
		c.queue[evicted] = entry
		c.head = (evicted + 1) % c.limit
		if c.next == evicted {
			c.next = c.head
		}
	}
	return true, nil
}

func (c *Corpus) guideWitness(tape *decision.Tape) decision.Witness {
	return decision.Witness{Subject: c.subject, Protocol: c.protocol, Choices: tape.Entries()}
}

// Entries returns independent snapshots in oldest-to-newest retention order.
func (c *Corpus) Entries() []Example {
	out := make([]Example, len(c.queue))
	for i := range out {
		e := c.queue[(c.head+i)%len(c.queue)]
		out[i] = Example{Witness: c.guideWitness(e.tape), Feedback: guideFeedback(e.feedback)}
	}
	return out
}

// Next returns a mutable input copy, round-robin among retained examples.
func (c *Corpus) Next() (decision.Witness, bool) {
	if len(c.queue) == 0 {
		return decision.Witness{}, false
	}
	w := c.guideWitness(c.queue[c.next].tape)
	c.next = (c.next + 1) % len(c.queue)
	return w, true
}

// Pin is explicit: improving a score never certifies a regression.
func (c *Corpus) Pin(name string, w decision.Witness) error {
	if strings.TrimSpace(name) == "" || c.pinned[name] != nil {
		return fmt.Errorf("empty or duplicate regression name %q", name)
	}
	if err := w.Validate(c.subject, c.protocol); err != nil {
		return err
	}
	c.pinned[name] = decision.Strict(w.Choices)
	return nil
}

func (c *Corpus) Pinned(name string) (decision.Witness, bool) {
	tape, ok := c.pinned[name]
	if !ok {
		return decision.Witness{}, false
	}
	return c.guideWitness(tape), true
}
