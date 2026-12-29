# ADR 0048: Compose safety proofs over one shared transition system

Status: Implemented in `e4f958a07e` for v0.8.0. Extends [0047](0047-inductive-invariant-verification.md).

## Evidence and decision

The [experiment](../../cmd/go4t/testdata/composition) ran on 00daef3, Go 1.27.5
linux/amd64 (`go test -count=1 -v ./cmd/go4t/testdata/composition`). It used
explicit ownership groups and a test-only proof planner, not a new proof rule.

| Model | Reachable states (separate BFS) | Independently checked laws | Search branches |
| --- | ---: | ---: | ---: |
| Source and grant | 28 | 8 | 127 |
| Mutual replicas | 4 | 5 | 12 |
| Three receivers | 216 | 7 | 225 |

Three receivers yield 792 possible positive implications, above the existing
256 limit. Ownership projection generated 72. Four rounds and 285,111 pair
visits retained `closedX && pendingX => invalidatedX` for each receiver.
The joint preservation proof exhausted the 10,000-step normalization limit;
the split proof using those discovered expressions passed over all 12 events.
The joint grant region also hit that limit, though proving just the monitor
with `sourceSafe` succeeded. These are not speedups: each law has its own fuel.

With only a cached check, both local guarantees still proved. The shortest
failure was `ConfirmCleanup Recheck Observe LoseEvidence Regrant`. Erasing
the monitor did not discharge the direct edge law. A cross-writer `FenceA`
broke B's helper after `SendB FenceB FenceA` and safety on `ArriveB`.
Both safety traces replayed on the mutants and were safe on the originals.
A deny-all implementation proved safe but failed a success example. A lone
replica was not inductive; mutual pre-state facts worked, a false base failed.
Omitting a receiver exhausted the experimental goal proof rather than reliably
diagnosing missing coverage. Check the partition before searching instead.

## Release verification

The CLI checks additional frame laws that the experiment did not generate.
On both Go 1.22.12 and 1.27.5, `go test ./cmd/go4t -run '^TestProveComposition$'`
proved the following models, checked the emitted packages with `go4t check`,
ran the positive scenarios, and independently explored the reachable states.

| Plan | Reachable states | Checked obligations | Proof branches |
| --- | ---: | ---: | ---: |
| Lifecycle | 28 | 14 | 207 |
| Relay | 4 | 11 | 12 |
| Delivery (automatic strengthening) | 216 | 19 | 279 |
| Rotation (source, inventory, grant, delivery) | 276 | 21 | 214 |

## User contract

Opt in with `go4t prove FILE_OR_DIR --composition Lifecycle`. The ordinary
`--invariant`, `--candidate`, `--strengthen auto`, budgets and `--emit-proof`
remain. No new syntax, runtime dependency, solver or implicit opt-in.
One named plan per package, in standalone line comments in one file:

```text
//go4t:composition Lifecycle
//go4t:effect safeStep
//go4t:component Source
//go4t:owns unused cleaned done
//go4t:events ConfirmCleanup ConfirmUnused Recheck LoseEvidence
//go4t:guarantee sourceSafe
//go4t:component Grant
//go4t:owns cachedDone reopened approvedAtOpen violation
//go4t:events Observe Regrant
//go4t:guarantee grantSafe safe
//go4t:assume sourceSafe
//go4t:reads done
```

The optional effect has signature `(State, Event) Bool`; it computes the
successor with the real `step`. Each component has nonempty owns, events
and guarantee lists. Every field and event has exactly one owner. Guarantees
are public state predicates with unique providers. An optional assume list
names another component's guarantees, not unchecked premises. An optional
reads list names foreign fields to include in candidate generation, not an
access grant. Reject malformed/unknown, repeated or unresolved clauses,
partial partitions, invalid function identities and model dependencies.

## Proof obligations and limits

For every guarantee generate a region (guarantee plus retained helpers), a
base and preservation over **all** events. Preservation may use its own
region and the named provider guarantees only in the pre-state. Cycles are
simultaneous induction, never unproved rewrites. Prove unconditional frame
laws for non-owned fields on each writer's events (semantic non-change, not
syntactic rejection of no-op writes). Prove that all regions imply the
requested target, and, when requested, the edge predicate on every event.
The target need not itself be a component guarantee. Each helper must be
established and preserved, never only assumed. A successful ordinary check
of a different theorem, a missing provider or a missing event must not pass.

Try the split plan without helpers first. On failure, project automatic
candidates per owns + reads group, deduplicate deterministically and enforce
the aggregate cap. Select on the full state and alphabet; explicit CLI
candidates are shared. Search is incomplete. It never establishes a proof.
Unlike the experiment, validate ownership, bind the frozen plan to the exact
source, validate serialized theorem shapes and check generated laws both
independently and normally. Emit a fresh ordinary checkable bundle only on
complete success. Do not raise limits or silently fall back to a weaker plan.

Only a replayed reachable failure of the requested target or edge is a
`COUNTEREXAMPLE`. Report its kind and event owner. A helper, frame or
contract failure alone is not one. Test every edge before visited-state
suppression; the initial state has no incoming edge. Preserve `BOUNDED`,
`UNKNOWN`, `UNSUPPORTED`, and distinguish failed obligations from traces.
Check normal progress examples separately. No liveness, unbounded participants,
independent package linking or automatic inference of ownership is claimed.

## Implementation boundaries

`internal/induction/composition_contract.go` fixes the handoffs. The plan
reader owns directives and typed resolution. The selector owns projection and
bounded selection. The proof builder owns splitting, frame laws and checked
bytes; the independent validator owns binding those bytes to the requested
plan. The trace runner owns concrete search/replay only. The orchestrator
alone issues verdicts and the existing CLI alone publishes. Test against the
three experiments, omitted/changed proof clauses, bad partitions, budget
cuts and both stale and cross-writer mutations. Keep the v0.7 path unchanged.

Internal functions (all in `internal/induction`):

- `resolveComposition(sys *System, name string) (compositionPlan, error)`
- `selectComposition(ctx context.Context, sys *System, plan compositionPlan, req Request) ([]engine.Candidate, engine.Selection, []compositionHelper, error)` where `engine` is `verify/induction`. No CLI/helper flags means no selection. Only a complete selection with no problem, bound, witness or initial failure may supply helpers.
- `certifyComposition(sys *System, plan compositionPlan, selected []compositionHelper, regionID string) compositionAttempt`
- `validateComposition(sys *System, plan compositionPlan, selected []compositionHelper, checked *types.Program) error` validates final resolved AST without trusting the renderer.
- `traceComposition(ctx context.Context, sys *System, plan compositionPlan, limits Limits) (compositionTrace, error)` returns a replayed violation, closed search or bound.

Proof file ABI (for independent checking): append one file `sys.ProofFile`
to a cloned module view. With `P = compositionPrefix(sys)` use private binders
`PState`, `PEvent`, pattern prefix `PField` (concatenate literally). First
all `PRegion0`, `PRegion1`, …, one per guarantee in component then guarantee
order. Body is the guarantee call followed by left-associated `&&` with
applicable helper expressions in selection order (`Owner == -1` or current
component). Next, in that order, `PBaseN` and `PStepN` pairs of explicit
inline laws, as in ADR 0047, using the region and for preservation adding
each named assumption call to the region precondition via left-associated
`&&`. Next, `PFrameN` in `sys.Events` order (N = zero-based event index;
skip events with no foreign fields), one state parameter, no precondition,
left-associated conjunction of `(step(s, E).field == s.field)` for every
foreign field in `sys.Fields` order. Last `PGoal` and optional `PEffect`,
requiring left-associated conjunction of all region calls, proving
`target(s)` and `effect(s,e)` respectively. All laws are predicates except
a frame with just one foreign field: the parser represents its single `==`
as a direct equation. No imports or other declarations. Explicit outer event matches for steps and
effect, only the checked ADR 0047 tactic subset. Aggregate frames under
preservation, effect under consequence. No success bytes until every check.
