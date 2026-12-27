# ADR 0035: Stability of Go observations across interference

Status: Accepted

## Context and decision

A cached `due` bit loses the instant at which it was read. Comparing two
pure decisions over that bit cannot see a clock crossing a deadline during
an intervening call. Rejecting all reuse also rejects monotone facts, such
as an already expired fixed deadline. Instead verify a signed predicate P
against each intervening relation R: P(old) and R(old,next) imply P(next).
Composition is by induction over the observed sequence, not an assumption
that any one relation is transitive. A new guarded observation starts a new
sequence; computing a predicate from an old clock reading does not.

Use a single ordinary go4t file with a `World` record and pure Bool functions
rather than adding alternate environment, fact and interference declaration
syntax to the language. Only `go4t freshness` interprets these line comments:

```text
//go4t:stable !due under timePasses
//go4t:observe drainDue due Clock.Now
//go4t:interfere observeWakeRequest timePasses
//go4t:require openGate !due
//go4t:pure logDecision
```

The optional clock names a call supplying the observation argument. Without
it, the Boolean call itself observes the world. Names are local functions or
Receiver.Method. Each binding is a trusted summary for **one logical resource**;
all observations of a predicate refer to that same resource. A required call
consumes its facts at entry; it may also interfere on return if declared.
No implicit stability for an unclassified call. Guard polarity, evaluation
order, shadowing, branch exits and cached timestamps matter. Unknown paths,
missing guards, unverified obligations and empty checks never succeed.

## Ownership and integration contracts

`internal/freshness/contract.go` separates path extraction, proof and replay.

* `internal/freshness/policy.go`, `proof.go` and corresponding tests own
  `Parse(source string) (*Policy,error)`, validating the ordinary source,
  directive syntax and signatures `P(World) Bool`, `R(World, World) Bool`;
  `Prove(p *Policy, o Obligation) (string,error)` returns the generated law
  text and nil only on acceptance by the existing checker. Check original
  laws separately. Do not classify a stuck proof as a counterexample.
* `extract/freshness*.go` owns `Freshness(path, function string, b freshness.Bindings)
  ([]freshness.Use,error)` on `extract.Load`'s typed objects. Report all
  reachable sink requirements, with ordered interference and positions;
  refuse unsupported effects or an exceeded path budget. No production edits.
* `cmd/go4t/freshness_witness*.go` owns `stabilityWitness(p *freshness.Policy,
  o freshness.Obligation, replay []json.RawMessage, timeout time.Duration)
  (verify.Report,error)`. Use the existing private module and generated Go
  exports to find or replay one violating pair of Worlds. Nil replay means
  search. A finite search miss is UNKNOWN, never PROVED. Replay checks the
  premise, relation and conclusion again; a safe pair is at most TESTED.
* `examples/verified-time` owns the complementary timed transition model,
  boundary events, consistency laws and separation of send from acceptance.
* CLI integration owns reporting, comparison, examples of actual Go and
  regression tests. `freshness POLICY.gt` checks explicit `stable` directives;
  `--go DIR --func NAME` checks obligations induced by Go uses instead.
  Compare with `--against DIR` under the same policy. Keep before and after
  verdicts distinct. Reuse ADR 0027 verdicts, not new law acceptance rules.

## Consequences

A counterexample refutes stability in the declared environment. The Go path
is a conservative, intraprocedural abstraction; its feasibility, call summaries,
identity and real elapsed time are not certified by such a pair. A passing
order check protects only up to the last declared interference before the
call. Atomic enforcement at the receiver is a different property. The timed
model must exhibit that distinction. Neither the finite search nor the Go
analysis can discharge a go4t law.
