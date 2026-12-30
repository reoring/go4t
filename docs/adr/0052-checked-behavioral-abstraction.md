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
