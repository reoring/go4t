# ADR 0052: Check a behavioral quotient and explain its distinctions

Status: Experiment, not a language or CLI change. Reference: v0.11.0 (5c76398).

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
