package property

import (
	"context"

	"github.com/reoring/go4t/verify"
	"github.com/reoring/go4t/verify/decision"
	"github.com/reoring/go4t/verify/guidance"
	"github.com/reoring/go4t/verify/shrink"
)

// Observation contains all named violations of the same preflighted input.
// Rejected inputs cannot report failures. An execution error is not a bug ID.
type Observation struct {
	Rejected bool
	Failures []verify.FailureID
	Feedback guidance.Feedback
}

// Campaign describes a single subject and observation protocol. Regressions
// run before fresh trials. Replay must reset and consume the exact tape.
// Candidates must yield strictly smaller inputs and stop on false. Observe
// sees only accepted fresh trials. All counters and budgets are per sweep.
type Campaign struct {
	Subject, Protocol                            string
	Trials, MaxFindings, ShrinkWork, ConfirmWork int
	FirstFailure                                 bool
	Regressions                                  []decision.Witness
	Next                                         func(index int) (decision.Witness, error)
	Replay                                       func(context.Context, decision.Witness) (Observation, error)
	Observe                                      func(index int, e guidance.Example) error
	Candidates                                   func(decision.Witness, func(decision.Witness) bool) error
}

// Finding counts an identity at most once per measured trial. Probes do not
// count. Distinct identities need not correspond to distinct root causes.
type Finding struct {
	ID        verify.FailureID  `json:"id"`
	Original  decision.Witness  `json:"original"`
	Reduced   *decision.Witness `json:"reduced,omitempty"`
	Count     int               `json:"count"`
	FirstSeen int               `json:"first_seen"`
}

// Harvest retains confirmed evidence independently of the completion reason.
type Harvest struct {
	Verdict       verify.Verdict `json:"verdict"`
	Completion    string         `json:"completion"`
	Trials        int            `json:"trials"`
	Accepted      int            `json:"accepted"`
	Rejected      int            `json:"rejected"`
	Unresolved    int            `json:"unresolved"`
	Probes        int            `json:"probes"`
	Confirmations int            `json:"confirmations"`
	Findings      []Finding      `json:"findings,omitempty"`
	Secondary     []Finding      `json:"secondary,omitempty"`
}

// Suite checks immutable typed inputs. A nil Mutate uses the codec's
// standard typed neighborhood. A custom mutation must not modify its input.
type Suite[T any] struct {
	Codec    Codec[T]
	Strategy *shrink.Strategy[T]
	Check    func(context.Context, T) (Observation, error)
	Mutate   func(parent T, seed uint64) (T, bool)
}

// SweepOptions pins trial semantics separately from search policy. Entries
// from another subject or protocol must be explicitly retested, not replayed.
type SweepOptions struct {
	Subject      string             `json:"subject"`
	Protocol     string             `json:"protocol"`
	Seed         int64              `json:"seed"`
	Trials       int                `json:"trials"`
	MaxFindings  int                `json:"max_findings"`
	ShrinkWork   int                `json:"shrink_work"`
	ConfirmWork  int                `json:"confirm_work"`
	FirstFailure bool               `json:"first_failure"`
	CorpusLimit  int                `json:"corpus_limit"`
	Regressions  []decision.Witness `json:"regressions,omitempty"`
	Corpus       []guidance.Example `json:"corpus,omitempty"`
}

type CampaignResult struct {
	Harvest
	Corpus  []guidance.Example `json:"corpus,omitempty"`
	Mutated int                `json:"mutated"`
}
