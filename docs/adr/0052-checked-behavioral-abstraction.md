# ADR 0052: Check a behavioral quotient and explain its distinctions

Status: Accepted for v0.12.0. Reference experiments: v0.11.0 (5c76398).

## Question and contract

[0051](0051-trace-conformance.md) found a history-dependent divergence after
complete transition coverage. Can a finite deterministic model tell us which
distinctions its future observations require, without a hand-written projection?

Fix the input alphabet. Include the initial observation (empty word), each
selected safety truth value, allowedness and the ordered result of every
allowed input. An unavailable input is distinct from a self-loop. Preserve
[0050](0050-temporal-verification.md) trigger, goal, enabled bits and edge
credit when requested. Equivalence means identical results on every finite
word under this contract. It is not equivalence under hidden events or
nondeterminism. Extra observable fields can only refine a partition.

Use stable partition refinement, not a search over syntax, to construct a
quotient. Re-evaluate correspondence from the concrete model, including
all missing slots and image coverage. An unsafe state must stay unsafe;
exactness is not safety. Independently distinguish every quotient pair by
checking contract tests. A state test, allowedness or an edge result can be
pulled back through an allowed event. Adding only tests that split an existing
block needs at most n-1 selected Boolean tests for n distinguishable states;
this does not bound evaluation cost or prove minimum expression size.

## Private handoffs

Root: `cmd/go4t/testdata/abstraction/`. The parent stages `lab/*.go` in a
private module with the actual emitted `go4trun/refinement` and
`go4trun/finalizer` packages. `lab/contract.go` and `lab/models.go` fix
inputs, profiles, predicate DAG and result types. No package imports this lab
in production. The parent connects the following experiments in one test;
inputs are immutable. Separate the explorer from the checker and never use
hand projections to discover classes.

- A, `lab/partition*.go`: `refine(Graph) Partition`, `experimentA(t *testing.T)`.
  Worker including Running-only Send, disabled vs silent and effectful loops,
  multiple rounds and tiny all-partition oracles.
- B, `lab/predicate*.go`: `basis(Graph) []Predicate` on a quotient and
  `experimentB(t *testing.T, minimize Minimize)`. Release with zero, one and
  two repairs. Derive actual tests and simplify on the armed domain.
- C, `lab/profile*.go`: `experimentC(t *testing.T, minimize Minimize)`.
  Compare Finalizer profiles on 748 states and 11,220 edges. Report field
  relevance only on comparable reachable pairs; check monotonicity.
- D, `lab/temporal*.go`: `experimentD(t *testing.T, minimize Minimize)`.
  Compare 81 fairness vectors, lift cycles within the entry fiber bound,
  including prefix extension, and replay on the emitted model.
- E, `controller/finalizer/abstraction*_test.go`, tag `conformancepoc`:
  command capability product before quotient, concrete edge provenance,
  actual Reconcile and separate observed coverage. Keep history probes.
- F, `lab/check*.go`: `checkExact(Source, Partition) error`,
  `checkBasis(Graph, []Predicate) error`, `checkPairs(Graph) error` (nil
  iff all pairs distinguishable), `experimentF(t *testing.T)`. Independently
  reject forged and nonminimal evidence; accept accurate unsafe models.
- G, `cegar*` in the root experiment directory: guided over-approximation,
  false and real witnesses, bounds and ordinary laws for containment without
  enumerating the large concrete product. Not an exact quotient.

Run `go test -count=1 -v ./cmd/go4t/testdata/abstraction` and, in `controller`,
`go test -tags conformancepoc -count=1 -v ./finalizer -run '^TestAbstraction'`.
These are finite development experiments. No claim about live scheduling,
external storage, arbitrary Go programs or a new proof rule.

## Follow-up experiment contracts

Keep the A–G fixtures as independent controls. H–J are private `package lab`
tests staged by `TestAbstraction`; K is an independent `package abstraction`
test using the same checkout compiler. No changes to public evidence, runtime,
language or CLI. The initial run used Go 1.27.5 on Linux amd64: 748 reachable
Finalizer states, 11,220 edges, 260 Full classes, 32 Temporal classes and
eight sufficient assignments among 81. These are comparison targets, not
inputs to a partition, candidate generator or checker.

- H (`lab/composition*_test.go`): take only reachable tuples of classes from
  Safety, Observation, Effects and Temporal. Join synchronized component
  outputs and successors and lift their behavioral tests by restricting
  observations to each component, not by testing class IDs. Compare the
  resulting relation and behavior with direct Full refinement, validate
  against fresh source callbacks and reject incompatible evidence. This
  reuse presupposes the same concrete domain, initial state, alphabet and
  transition semantics; adding a command is not adding an observation.
- I (`lab/guard*_test.go`): recover both applicability and rejection from
  Patch traces, with all raw Boolean fields eligible, no preselected armed
  subset. Check on all reachable Release states, including the two repair
  variants. Distinguish a guard supported by evidence of an attempt from a
  non-unique factorization of the rejection bit alone. Include a restricted
  vocabulary control and report equivalent candidates.
- J (`lab/measure*_test.go`): separate graph discovery/materialization,
  refinement, certificate construction, verification and one vs 81 temporal
  checks. Use the same engine and fairness vectors on both sides. Report
  actual encoded evidence bytes and isolated peak memory; distinguish the
  exhaustive pair oracle from normal certificate checking. Compare costs
  including setup, not just state counts. Timings are observations, never
  pass criteria. Exclude compiler startup from model timings.
- K (`generation*` beside `cegar/`): keep two wrapping Int generations in
  the concrete model and use equality in the actual delivery decision.
  Contrast copying a generation with incrementing it: test loss of exactness,
  a sound may relation, feasibility, refinement or explicit unknown, and
  real failure replay. Require ordinary laws for start, transition inclusion
  and safety reflection and a falsified unsound transition rule. No claim
  to solve arbitrary integer relations or to synthesize the may table.

## Measurements and decision

On Go 1.27.5 the independent pair oracle, reachable correspondence and
certificate checks agreed. A found 9 Worker classes (10 with Running-only
Send); B found 7/8/9 Release classes and 2/3/4 Ready classes across the
repair alphabet variants. C found 1/156/43/43/32/260/428 classes for safety,
observation, effects, safety+effects, temporal, full and full+reply. D lifted
73/73 counterexamples, extending 69 prefixes. E covered 371 product edges,
329 quotient edges and 440 detail edges, 251 observed directly. F rejected
39 controls. H composed Full in either order with 207 lifted nodes vs 197
direct. I inferred armed from attempts: without it three rejections were
mispredicted. J found one query slower with setup (20.69 vs 12.57 ms), 81
with replay faster (87.28 vs 122.61 ms), no peak RSS saving. DAG JSON was
larger for Temporal but smaller for Full. Use explicit opt-in and one DAG
format. G and K checked safety overapproximations; equality alone did not
determine future equality after increment. Neither CEGAR nor durable caches
belong to this exact engine.

## Implementation handoffs

Use `verify/abstraction/model.go` and `diagnostics.go`. Zero-based BFS IDs,
sparse rows sorted by event, no synthetic terminal outside temporal.Check.
Keep slices immutable. All helpers receiving ctx must check cancellation.
Wrap ErrLimit for cuts. All algorithms are independent of the lab. No
internal imports in embedded engines. Contracts (ctx is context.Context,
S comparable, m Model[S], g Graph, l Limits, p Plan, a Artifact):

- A `graph.go`, `partition.go`: `discover(ctx,m,p,l) (Graph,[]S,error)`
  and `refine(ctx,g) (Graph,[]int,error)`; own structural model validation.
- B `validate.go`: `Validate(ctx,m,a,l) Validation` independent BFS, canonical
  total map, fresh label/output comparison, then C's checkBasis. Deep-copy
  into CheckedModel only on both successes. `(*CheckedModel).Artifact() Artifact`
  returns a detached copy. No calls to discovery or refinement.
- C `certificate.go`, `distinguish.go`: `basis(ctx,g,l) ([]Predicate,error)`,
  `checkBasis(ctx,g,tests []Predicate,l) error` (g is Graph), and
  `Distinguish(ctx,checked *CheckedModel,left,right int,l) Contrast`.
  StateIs uses kind "state", OutputIs "output", others "allowed"/"pre".
  Unused fields zero. Independent reevaluation; no private facts or class
  ID comparisons in the DAG. A successful contrast is COUNTEREXAMPLE.
- D `explain*.go`, `relevance*.go`: `explain(ctx,m,states []S,g,a,l)
  (*Diagnostics,error)`; g is the detail graph. No-match or candidate cuts
  never change the partition. Use the typed Facts/Predicate callbacks.
- E `temporal*.go`, `lift*.go`: `CheckProgress(ctx,m,checked *CheckedModel,
  opts temporal.Options,l) temporal.Result`. Remap and replay every witness
  including suggestions on actual callbacks. Preserve the existing result
  and progress replay format; Checked and Transitions refer to quotient.
- F `replay/commands*.go` and tagged controller test: bounded product first,
  use Build on product with projected labels and ordered marks; preserve
  capability and checked edge provenance during preflight and execution.
- G `internal/verification/abstraction_emit*.go`: `EmitAbstraction(ctx,a)
  ([]byte,error)` generates canonical abstract.gt, checks and recompiles
  trusted output, compares every class/input. Never compile loaded review
  files. Source output optional; no raw concrete projection source by default.
- H `verify/abstraction/compose*.go`: compose compatible checked components
  with synchronized transitions, lifted component DAGs and fresh validation;
  internal operation, no cross-run cache. Preserve component observation scopes.
- I `internal/verification/abstraction_{plan,driver,run}*.go`, directive
  reader in progress_plan.go: `Abstraction(ctx,req AbstractionRequest)
  (AbstractionReport,error)` resolves the requested Plan from source, invokes
  `abstraction.Run(ctx,m,request) Result` in the compiled driver and binds
  source/tool/environment/plan/limits. Progress options are supplied resolved.
  Keep `readModelDirectives` compatible with both previous callers.
- Main owns `Build(ctx,m,p,l) Result`, `Run(ctx,m,req Request) Result`,
  CLI, publication/strict pinning, progressEvidence and integration. A
  supplied Check must be revalidated, not reconstructed by the explorer.
  For loaded artifacts bind the independently requested Plan, not just its
  name. Keep the observation schema typed. Diagnostic facts stay private
  except for requested symbolic explanations. Default CLI ceilings: 100000
  states, 2000000 edges, 30s, 20000000 certificate cells, 4096 predicate
  candidates, 2000000 lifted steps; no partial model on failed validation.
