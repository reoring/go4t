# ADR 0051: Compare histories, required observations and effects

Status: Proposed; experiments on v0.10.0, not a new CLI or public API.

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
