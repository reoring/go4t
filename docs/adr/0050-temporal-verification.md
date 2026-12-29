# ADR 0050: Response properties and sufficient fairness assumptions

Status: Proposed. Experiments on v0.9.0; no new CLI or production verdict.

## Semantics and trust boundary

A success path is not a guarantee of eventual success ([0039](0039-controller-composition.md)).
Check `G(P -> F Q)` on a closed finite transition graph. F includes now.
A counterexample needs a reachable `P && !Q` followed by an infinite suffix
avoiding Q. P need not persist. This is one response obligation, not request
matching, deadlines, cancellation or arbitrary LTL. A user report about stale
observations motivates a retry example; neither that report nor this PoC
establishes liveness of a product, provider or dynamic population.

An allowed edge is a possible step. Keep self-loops and parallel labels even
when a destination has been visited. Enabled means there exists an allowed
outgoing edge taking the action. Taken is action credit on an edge, not the
label alone or a change in state. Check exact enabledness on the **original**
graph, not again after restricting the search. Give a genuine terminal state
a synthetic `@terminal` loop taking no action. Never totalize a restricted
subgraph. On a finite total graph with these exact action semantics, every
reachable vertex can reach a bottom SCC whose internal edges can all be
traversed infinitely often. Such a walk satisfies even strong fairness for
every action. Check reachability of the trigger separately; do not count an
unreachable trigger or an inconsistent model as progress.

For a nonempty closed walk, weak fairness requires that the action be disabled
somewhere or taken somewhere. Strong fairness requires that it be disabled
everywhere or taken somewhere. Only edges **in the walk** earn credit. A fair
subcycle can survive inside an unfair maximal SCC; a fair walk may repeat a
vertex. Replay the prefix from the initial state, verify the trigger index,
absence of Q from that point on, closure and fairness. A finite repetition
without closure is not a witness. Only a complete graph can establish absence
of such a violation. No finite search yields `PROVED` or arbitrary-N liveness.

Fairness synthesis proposes a sufficient set, never an implicit change to
the question. Order each action by `none < WF < SF`. For each retained
component preserve a counterexample when weakened one level, all others
fixed. This establishes pointwise minimality, not global necessity or minimum
cost. A loop fair at maximum strength prevents a solution in that vocabulary.
Physical scheduling, delivery and completion need separate evidence under
[0046](0046-verification-contracts.md); no contract receipt prunes the graph.

## Experiments and handoffs

Keep all experiments in `cmd/go4t/testdata/temporal/` package `temporal`.
`contract_test.go` defines the graph, prefix paths, `fairness` masks, `lasso`
and `solution`. Pass a prepared full graph to all slices. Never edit the
compiler, model under test, or existing budgets. A and B can use different
cycle algorithms to cross-check. Main owns the integrated oracle, comparison
and final verification. Functions below are test-only handoffs, not public APIs.

- A (`response_test.go`): `unfairResponse(g graph) *lasso` (no scheduling
  assumptions), `replay(g graph, f fairness, l lasso) error` independent of
  search. Compare no-monitor search with a pending-bit product. Challenge
  terminal, no-op, fleeting trigger, same-state completion and malformed walks.
- B (`fair_test.go`): `fairCycle(g graph, keep []bool, f fairness) (at int,
  loop []string, ok bool)`. Search the induced graph on keep; no initial
  reachability filter here. Re-decompose after strong violations, construct
  a closed walk satisfying all required actions. Distinguish WF and SF,
  fair proper subcycles, combined walks and impossible enabledness.
- C (`rank.gt`, `rank_test.go`): check a finite phase order, nonincrease,
  strict progress while pending and enabledness using ordinary laws. Break
  each separately. These are local facts, not a checked temporal theorem.
- D (`finalizer_test.go`): `finalizerGraph(t *testing.T, mutant bool) (graph,
  func(lasso) error)` supplies the unprepared graph of the actual generated
  Finalizer and a concrete model replay. Check all 748 original reachable
  states and safety, and a distinct safe-but-stuck mutation. Trigger Deleting,
  goal Released or Replacement. Keep all 15 input labels. Bits 0..3 are
  Observe, Submit, DeliverClose and FinishClose. Credit Observe on successful
  observation; Submit only when executing a cleanup Close or fresh Release;
  DeliverClose when closing; FinishClose when the receipt is Closing. Use
  original execution and evidence boundaries. No inferred provider fairness.
- E (`synthesis_test.go`): `synthesize(g graph, candidates uint64, check oracle)
  solution` over eligible inputs. Counterexample-guided choice and weakening,
  compare with independent enumeration on small instances, include alternatives
  and an unexcludable cycle. Main supplies the B oracle for real models.
