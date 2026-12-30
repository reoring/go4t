# ADR 0051: Compare histories, required observations and effects

Status: Implemented in `f538d0c18f` for v0.11.0 after the v0.10.0 experiments below.

## Evidence boundary

A verdict belongs to a specific subject, relation, reference and scope.
Executing Go traces gives at most `TESTED`. Exhaustively checking a closed
finite detail model against a projection can give `EXHAUSTIVE` for that
relation, not for the implementation. Neither yields a general proof or
closes an external assumption. In particular a finite unfolding of an
[0050](0050-temporal-verification.md) loop is not proof of divergence or
fairness. Do not change the one-to-one contract of [0046](0046-verification-contracts.md)
`replay.Run`; reuse `replay.Adapter` for test-owned execution and readback.

Check the initial projection, then fix the expected abstract transitions,
required observations, effects and optional cost budget **before** executing
a command. Expansion depends on the matched pre-observation, command and
prescribed input/fault, never on the actual post-state. A command may map to
zero or more model events. Check resulting projections at instrumented
boundaries, not imagined interleavings. Preserve the order, target and
freshness of required observations, and distinguish attempted, delivered,
committed and acknowledged effects. A lost reply does not imply rollback.
Undeclared writes fail even if the state did not change. As in [0032](0032-refinement.md),
allow redundant reads to disappear only with an explicit stability guarantee.

`MATCHED` concerns only exercised comparisons. A comparable difference is
`DIVERGED`; an unavailable boundary or missing evidence is `INCONCLUSIVE`;
an invalid plan or malformed trace is `INVALID`. Never coerce an unknown
observation into a known false value. Keep the complete model denominator
separate from mapped, executable, exercised, observed and matched transitions.
Do not store live secrets, raw client objects or credentials. The adapter
owns isolated reset, observation without mutation, and teardown.

## Implementation contract

Use `go4t explore MODEL --conformance NAME --coverage transitions
--emit-traces NEW_DIR`. Transition cover includes reset and self-loops.
Only a complete deterministic graph gets `EXHAUSTIVE` **model generation**.
Use the compiled model, not an approximate simulator. Re-execute each
prefix against the model before publication. Freeze source closure, plan,
tool, limits, build settings and optional explore contract. Publish
`suite.json` and `evidence.json` atomically. An optional evidence gate
never erases a model result or establishes implementation conformance.
Keep the suite digest outside untrusted artifacts. Never deserialize
executable code, instructions to load a plugin, or application observations.

One entry-file plan: `//go4t:conformance NAME`, `//go4t:observe FUNC` for
a public `(State) Observation` returning a nonempty flat named record of
Bool or nullary enum fields. Export field keys in **source spelling** and
values as `true`, `false` or source enum constructors. Optional
`//go4t:effects FUNC` returns `List[Effect]` on `(State, Event, State)`;
`Effect` is a nullary enum. Optional `//go4t:reads LABEL ...` classifies
some of these ordered marks as required observations rather than effects.
Optional `//go4t:cost FUNC` with the same arguments returns nonnegative
Int. `//go4t:allowed FUNC` as in progress applies to both when present.
Reuse existing finite State, Event, initial, step. Allow progress and
conformance declarations on the same entry; no unknown directive is ignored.
New mode is exclusive of progress, population, invariant, replay and
save-test. States, depth, timeout, edge and total path-step limits apply.
Truncated generation never emits a seemingly complete suite.

### Go handoffs and acceptance

`verify/conformance` (alias `c`) is embedded in private drivers. No imports
from internal packages or new dependencies there. `model.go`, `compare.go`,
`refinement.go`, `replay/conformance_types.go`, and
`internal/verification/conformance_types.go` fix the shared APIs.

- Generation: `c.Generate[S comparable](ctx context.Context, m Model[S], id Identity, limits Limits) Generation`, `(*Suite).Validate(pin string) error`. Deterministic BFS, per-edge coverage, structural/digest checks, only projected data. Bounds are inclusive, zero unlimited except depth (-1 unlimited).
- Compiler integration: `verification.Conformance(ctx context.Context, req ConformanceRequest) (ConformanceReport, *c.Suite, error)`. Resolve the typed profile above, private driver and metadata/contract gate. No filesystem publication here.
- Go comparison: `replay.Conform[T any](ctx context.Context, s *c.Suite, plan Plan[T], adapter Adapter[T], paths [][]string) (ConformanceResult,error)`. Nil paths selects the entire model suite in identity mode. Explicit paths are implementation commands, not labels to guess. Validate the whole plan before reset. Grouped expansions count as traversal, not intermediate observations. Bounded history and minimization reuse the same frozen comparison. Keep `Run` unchanged.
- Finite refinement: `c.Refine[D,A comparable](ctx context.Context, relation Refinement[D,A], limits Limits) RefinementResult` on pure deterministic systems, BFS, pre-state mapping, independent concrete safety and comparison of required observations, effects and cost. Not an implementation proof.
- Shrinking: `replay.Shrink(ctx context.Context, path []string, run Probe, budget int) (ShrinkResult,error)` requires the same immutable subject, suite and full difference, a final reset and a completed deletion sweep. `ShrinkResult` has `Path []string`, `Calls int`, `Minimal bool`, `Result ConformanceResult`.
- History: `replay.Distinguish[T any](ctx context.Context, s *c.Suite, plan Plan[T], adapter Adapter[T], opts HistoryOptions) (HistoryResult,error)`. Bounded fresh runs, distinct matched prefixes, common suffixes in BFS order. Never merge concrete endpoints by an abstract row. Also provide experimental `replay.Suggest` over observed Boolean contrasts, deterministic alternatives, explicit budget, no implicit spec changes.
- Temporal: `replay.Unfold[T any](s *c.Suite, plan Plan[T], source, confirmed []byte, commands []string, repeats int) (Unfolding,error)`. Strictly validate a matched progress search and concrete model replay pair, exact finite expansion and capability boundary. It returns preflight evidence, never a claim to have executed Go; use `Conform` to execute the finite commands. Bind both model and trace identities.
- Main owns comparison semantics, CLI routing/publication, selective integration,
  real Finalizer acceptance and bilingual documentation. Go callers retain
  responsibility for read-only observations, fixture cleanup and trusted pins.
  Research suggestions are not a new proof verdict or automated abstraction.

### Integrated acceptance

The production CLI regenerated the same Finalizer denominator and 10,473
paths on Go 1.22.12 and 1.27.5. `TestConformanceAPI` on Go 1.27.5 consumed
the pinned suite using the real Reconciler and disk Store with a fake
Kubernetes client. The five plans traverse 59 distinct reference edges.
Only 13 distinct edges were observed as individual transitions; all 13
matched. The other grouped operations are covered by command-boundary
comparisons, not by invented intermediate observations. All 45 checkpoints
matched. The public runner reported the same first divergent command as
the independent oracle on all eight isolated source mutations.

`TestHistoryAPI` covered all ten abstract edges before finding the stale
grant separator in 401 bounded fixture runs. The public minimizer retained
the six-command witness and the guarded target passed it. The public
finite relation checker matched the independent explorer's closed graph
counts and all eleven first-failure paths and categories. A separate CLI
fixture uses `ConformLoop` to execute three actual Poll commands for a
validated model loop; substituting a different loop failed before reset.
These are finite tests, not a promotion of the external evidence gate.

## PoC contracts

Root fixtures live in `cmd/go4t/testdata/conformance` (package `conformance`).
The shared `model.go` compiles the actual Finalizer model and can execute fresh
paths without its BFS table. `contract.go` defines diagnostic identity and
history facts. Controller probes are opt-in `conformancepoc` tests under
`controller/finalizer`, using that module's toolchain and existing isolated
client, Store and wire boundaries, with no production changes. All mutations
are local to a test, temporary overlay or temporary module.

- A `generation_test.go`: deterministic transition-cover suite for the full
  748-state model including all 11,220 labeled transitions. Compare every
  prefix by independent execution; challenge missing, redirected or forged
  edges, incomplete bounds and self-loops. Provide `cover(r *Reference)
  [][]string` returning paths as source event names.
- B `controller/finalizer/conformance_test.go` and optional `conformance_mutation_test.go`:
  compare actual Reconcile with model expectations using predeclared grouping.
  Exercise UID and RV separately, stale evidence, duplicate send after lost
  reply, premature release, stable write, wrong target and missing wake-up.
  Keep attempted versus committed versus acknowledged distinct. Run isolated
  mutants against the same oracle. No live cluster or envtest claim.
- C `refinement_test.go` and `refinement/`: finite deterministic details and
  abstraction, including the four UID/RV combinations. Check the initial
  projection, commuting transitions, safety reflection and ordered effects.
  Break guards, projection and observation without relying on a final-state
  comparison. Include a worker-local abstraction with shared state.
- D `shrink_test.go`: `shrink(path []string, run Probe, budget int) (short
  []string, calls int, minimal bool)` minimizes an initial divergent path.
  Require identical Difference, valid inputs, fresh reset and final replay.
  A completed deletion sweep establishes one-minimality only. Never promote
  errors, unobservability or budget exhaustion to a minimal counterexample.
- E `controller/finalizer/conformance_temporal_test.go`: consume the existing
  progress report, replay a bounded prefix/loop on actual Go operations where
  the boundary exists. Demonstrate an unavailable interleaving explicitly.
  Split or inject only at real test seams. Distinguish concrete replay from
  model-only replay and do not use scheduling fairness as an oracle.
- F `history_test.go`: `historyContrasts(t *testing.T) []Contrast` exercises
  a deterministic Go fixture via an adapter. One shortest prefix per state
  covers every abstract transition but misses a stale grant; distinct histories
  plus a shared separating suffix of at least two commands expose the error.
  `historyProbe(path []string) Result` resets and replays either branch.
- G `suggest_test.go` (research): `suggest(contrasts []Contrast) [][]string`
  returns deterministic inclusion-minimal alternative sets of pre-state facts
  hitting all differences. Reject uncovered contrasts and recheck safety after
  refinement. Separating samples does not establish global sufficiency or
  authorize an otherwise invalid target.

Main integrates F with D and G, cross-checks A against transition counts and
keeps metric denominators distinct. Ranking, automatic CEGAR, temporal
refinement and implementation-wide `PROVED` are not part of these trials.

## Experimental evidence

From the root, use `go test -count=1 -v ./cmd/go4t/testdata/conformance`.
In `controller/` use `go test -tags conformancepoc -count=1 -v ./workflow
./finalizer -run 'Test(ReceiverConformance|Conformance|TemporalConformance)'`.
The latter module requires Go 1.26.9 or newer. The experiments use temporary
directories, local data only, no installed CLI, live Kubernetes or provider.

### What was actually covered

The deterministic shortest-prefix suite exercised all 11,220 source/event
edges of the 748-state Finalizer, including 7,174 self-loops. Sharing BFS
tree prefixes left 10,473 traces, 121,708 steps, maximum length 20. Replaying
against the emitted model from initial state without consulting the BFS
table matched every prefix. Fourteen controls caught missing, altered,
redirected, bounded or inconsistent evidence. This is model coverage only.

`controller/workflow/conformance_test.go` projects that reference onto a
pre-protected receiver with one queued grant. The test uses `replay.Adapter`
and the real disk Store. It covered 25/25 executable grouped commands at
14 model boundary states, resetting for each trace and observing each
boundary twice. Two deliveries after close were rejected. The four model
events `Observe Submit DeliverClose FinishClose` map to a single synchronous
close. No intermediate Closing state is claimed as an implementation
observation. Owner deletion is a fixture input, not an API-server test.

### Real Reconcile versus two finite refinements

The five Go scenarios expanded to 83 model events, traversing 59 distinct
reference edges out of 11,220. There were 40 fixture commands, 24 calls to
the real Reconcile and 45/45 matching checkpoints including resets. These
are three different units. No claim that 59 intermediate states were observed
or that all remaining model transitions can be driven through Reconcile.

Eight isolated Go source overlays diverged at the intended first command:
UID-only and RV-only mismatches let stale patches commit (6); using an
errored receipt caused a patch (11); retrying after a lost Apply reply
duplicated a send (3); accepting an asynchronous acknowledgement as closure
released early (3); a stable pass patched without need (5); Close targeted
the wrong key (6); waiting in Closing lost its timer (4). The client is a
Kubernetes fake, including a synthetic replacement with unchanged RV.
The asynchronous receipt is an explicit provider seam; the real Store
remains atomic. No baseline controller failure was observed in those tests.

Separate finite relations, evaluated using emitted Go, closed as follows:

| Detail model | Reachable states | Distinct projections | Checked edges | Zero-event expansions | Multi-event expansions |
| --- | ---: | ---: | ---: | ---: | ---: |
| Release | 11 | 7 | 55 | 40 | 2 |
| Worker with shared fence | 14 | 9 | 70 | 44 | 0 |

All four UID/version combinations were reached. Eleven mutants diverged
only on the changed side when replayed, including an extra write with no
state change, a broken projection, lost sibling protection and missing
local or shared fences. Separately, `TestPlans` in `examples/verified-refinement`
reconfirmed savings only under stable reads (3→2, 5→4, 6→5 method calls).
Root experiments passed on Monstera with Go 1.22.12 and 1.27.5; the
controller and cost fixtures passed on Go 1.27.5.

### The schedule is part of the evidence

The full Cleanup lasso and all four weakening witnesses from v0.10.0 were
`INCONCLUSIVE` at the available Go boundaries. Neither an independent
`Submit` without a read nor an extra observation halfway through an atomic
Store close can be injected on demand. The adapter rejected these instead
of dropping events. A temporary allowed-event restriction (12 states, 13
edges) found `Observe Submit Delete Observe` followed by `(Restart Observe)`.
The original unrestricted model accepted the same lasso on replay.

The Go fixture interrupted `Reconcile` three times at entry to `Provider.Close`
before wire delivery, reopening the disk Store each time. It then allowed
delivery, checked a fresh authoritative observation and saw release. This
is seven finite fixture commands including the progress control. It is not
an operating-system crash, equality of complete Go states or evidence that
the implementation can execute the loop forever. A practical generator
should expose the adapter's scheduling boundaries before selecting traces,
then validate any selected trace against the original model.

### Why one prefix is insufficient

On a controlled two-generation Go fixture, the corrected and stale-cache
variants both matched 10/10 legal transitions from one shortest prefix per
abstract state. Exploring additional histories from matching prefixes found
zero stale effects on 22 guarded edges and two on 34 mutant edges. With
`grant` versus `grant revoke restart regrant`, both endpoints looked ready.
Only the common two-step suffix `prepare commit` exposed the old target.
The shortest separator claim is for this finite synchronous product.

The integrated check shrank two padded histories to the same six-command
failure and replayed them safely on the guarded implementation. A separate
lost-reply ledger shrank from 261 commands to `select-B charge/drop restart
retry` in 29 probes. One-minimal is not shortest: another constrained trace
retained three commands despite a one-command alternative.

### Research: distinguishing facts are not safety evidence

For the stale-cache pairs either `generationMatches` or `grantFresh`
separates the samples. A second fixture exposed overfitting: `restarted`
alone separated the training pairs but failed on a held-out case. Adding
`hasGrant` and `issuedAtTwo` eliminated collisions across 40 checked edges.
The mutant could still be deterministic while violating the original target
requirement twice. Minimal fact sets agreed with brute force for 256 difference
families over three facts in both orders. This finite search may be exponential.
