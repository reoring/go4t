# ADR 0050: Response properties and sufficient fairness assumptions

Status: Implemented in `a9200e7b28` for v0.10.0 following the v0.9.0 experiments below.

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

## Implementation contract

`go4t explore MODEL --progress NAME [--fairness none|declared] [--suggest-fairness]`
selects a single response property. Default `none`: never silently assume
fairness. `declared` explicitly selects the weak/strong lists. Suggestions
start from none and never replace the main verdict, receipt gate or exit
code. States, edges and timeout bound the complete search; a depth frontier
is a bound, not a terminal state. No population mode, safety `--invariant`,
`--save-test`, automatic ranking proof or general LTL in this path.

Standalone line comments in one entry file, one plan per package:
`//go4t:progress NAME`, `//go4t:when trigger`, `//go4t:eventually goal`.
Optional `//go4t:allowed allowed`, `//go4t:enabled enabled`,
`//go4t:taken taken`, `//go4t:weak E1 E2`, `//go4t:strong E3`,
`//go4t:candidates E1 E2 E3`. One occurrence each; no duplicate names
within a list or overlap of weak and strong. Candidates default to the
declared actions, or all events if none declared. Explicit candidates are
independent of the declared fairness. Up to 64 distinct tracked actions.
Use the existing initial/step and nullary Event; allow pure local module
imports including the existing Finalizer policy. Trigger/goal take State,
allowed/enabled take (State,Event), taken takes (State,Event,State);
each returns Bool. Only a taken occurrence of E can earn credit for E.
Default allowed and taken are true; default enabled is derived from credit.
Check explicit enabledness on every reachable state for every event; an
impossible event cannot be enabled. Retain every allowed edge, even when
unchanged. Synthetic terminal stutter is not an action.

`EXHAUSTIVE` requires graph closure, eligible trigger, fair continuation
and no fair violation. No reachable trigger means `UNKNOWN`; inconsistent
enabledness is `UNSUPPORTED`. A concrete replay reruns the original functions
from initial, not the graph. On a changed model an uncontracted replay may
cease to violate (`TESTED`, nonzero); malformed labels and evidence are not
tests. Only a reproduced fair closed walk earns `COUNTEREXAMPLE`. Contracted
replay binds the exact source closure, event order, fairness mode and strengths,
limits, tool, build identity and contract. Reuse explore receipt semantics,
but require an event-specific dependency for every applied fairness action.
Missing evidence blocks adoption; no contract is untracked. Never upgrade a
model verdict on the strength of external receipts.

### Internal boundaries

`verify/temporal/model.go` and `internal/verification/progress_types.go` fix
the shared types. Use these handoffs; the CLI owns snapshotting and output:

- `verify/temporal/graph.go`: `build[S comparable](ctx context.Context, m Model[S], a actions, opts Options) (graph, uint64, error)` returns the BFS graph and edge count, including synthetic loops. `errLimit` wraps incomplete work; `errInvalid` wraps inconsistent semantics. Treat zero state/edge limits as unlimited and depth -1 as unlimited.
- `verify/temporal/fair.go`: `fairCycle(ctx context.Context, g graph, keep []bool, f fairness) (*cycle,error)` searches only the induced subgraph, nil on complete absence. Return event indices (terminalEvent is -1).
- `verify/temporal/replay.go`: `replay[S comparable](ctx context.Context, m Model[S], a actions, f fairness, l Lasso) (*Witness,error)` reruns the supplied path. A nil witness without error means the path no longer violates. Malformed indices/events are invalid. Report loop-only Analysis in actions.names order. Terminal-only loops are DEADLOCK.
- `verify/temporal/synthesis.go`: `synthesize(ctx context.Context, a actions, candidates uint64, check oracle) (*Suggestion,error)`. Learn from replayed Witness.Analysis. Use `EXHAUSTIVE` for an independently queried sufficient set and `COUNTEREXAMPLE` with `UNAVOIDABLE_FAIR_LOOP` for a witness fair even at maximum strength. Stable order; no oracle error counts as success.
- `internal/verification/progress_plan.go`: `resolveProgress(req ProgressRequest) (progressPlan,error)` validates directives, function signatures and pure dependencies using original source names.
- `internal/verification/progress_driver.go`: `runProgress(ctx context.Context, module *driver.Module, exports codegen.ExportTable, plan progressPlan, opts temporal.Options) (temporal.Result,error)` consumes a module after `generate`, uses `temporal.Check(model,opts)` in a private driver and validates transport. Never issue a proof verdict.
- `internal/verification/progress_evidence.go`: `progressEvidence(ctx context.Context, dir string, req ProgressRequest, plan progressPlan) (ProgressReport,*temporal.Lasso,error)` binds the question and validates replay. `finishProgress(req ProgressRequest, r *ProgressReport)` applies receipt/missing-selector gates and fingerprints returned counterexamples. `req.Options.Fairness` and `.Candidates` are resolved by the orchestrator before these calls. Replay must match name, mode, strengths, alphabet and intact trace including pending index. Synthesis toggle does not affect the question.
- Main owns the public engine `Check`, prefix reachability, continuation,
  structural gates, CLI integration, docs and acceptance. Preserve independent
  PoC comparisons; production packages never depend on testdata.

## CLI acceptance

`TestProgressFinalizer` exercises the imported [Finalizer model](../../controller/finalizer/model/lifecycle.gt).
On Go 1.22.12 and 1.27.5, the production CLI reproduced the experiment's
748 states, 11,220 transitions and six synthesis queries. The unconditioned
counterexample replayed, `--fairness declared` was exhaustive and all four
one-level weakenings gave concrete loops. The lost-Close variant preserved
the `Submit Observe` obstruction at maximum candidate strength.

The example [contract](../../controller/finalizer/model/cleanup.json)
keeps all four external claims open, so the conditional result is still
blocked for adoption. `TestProgressContracts` checks evidence attribution
and invalidation after changing the applied strength. The production engine
is independently compared to walk-summary saturation on 2,304 fixed-graph
questions in `verify/temporal/check_test.go`. These checks do not discharge
the environmental claims.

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

## Experimental evidence

Run `go test -count=1 -v ./cmd/go4t/testdata/temporal` from the module
root. Go 1.22.12 and 1.27.5 on linux/amd64 gave identical decisions.

- A: 33,032 labeled property/graph combinations on one to three vertices
  agreed with the independent pending-bit product. 8,292 lacked a reachable
  trigger; 12,410 violating walks replayed. A terminal pending state fails;
  a state whose only outgoing edge reaches the goal does not.
- B: SCC pruning retained a fair proper subcycle and constructed a walk
  revisiting its hub for separate fairness credits. On 256 graphs with
  two pending states and one goal, all 2,304 fairness decisions matched a
  separate finite search over accumulated enabled/taken walk summaries.
  Synthesis feasibility and minimality also agreed on all 256 graphs.
- C: `go4t check` accepted eight local rank laws. All six isolated mutants
  produced concrete counterexamples to their intended law, and the positive
  retry example completed. There is no `PROVED` liveness result.
- E: seven small ring families used 22 oracle queries in total. Their
  results agreed with independent enumeration of 189 hypothesis vectors,
  including two incomparable minimal answers and an impossible case.

### D + E: Finalizer

The original generated model had 748 reachable states and 11,220 labeled
edges. The unique pointwise-minimal sufficient vector among the four
declared actions was `WF(Observe), SF(Submit), WF(DeliverClose),
WF(FinishClose)`. Of 81 vectors, eight sufficed. Synthesis used six oracle
queries before the separate checks. The following loop fragments come from
actual weakening witnesses replayed from the initial state; they are not
claims of shortest counterexamples.

| One-level weakening | Repeated suffix |
| --- | --- |
| Drop WF(Observe) | `Submit` |
| SF(Submit) to WF(Submit) | `ReadFailed Observe` |
| Drop WF(DeliverClose) | `Observe Submit Observe` |
| Drop WF(FinishClose) | `Observe` |

The loop `Restart Observe` after `Observe Submit Delete Observe` also
survived all four weak assumptions but not strong Submit. Losing the Close
request at Submit preserved `safe` on all 232 reachable states (3,480
edges), yet none of the 81 vectors sufficed. Even maximum fairness admits
`Observe Submit Authorize Delete LoseDatabase EditSpec Observe` followed by
`(Submit Observe)` forever. Delivery cannot rescue a request that never
became deliverable. Synthesis found the obstruction in two queries.

Separately, a synthetic five-state model consumes an observation on detach
and requires a fresh observation before removal. Repeated expiry required
strong fairness for both effects plus weak observation. Replacing expiry
with a retry preserving valid evidence needed only weak fairness for each.
These are different environmental models, **not** permission to reuse stale
evidence. No product code, provider assumptions or adoption decisions were
changed. No release surface was added.
