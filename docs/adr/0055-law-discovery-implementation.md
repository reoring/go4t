# ADR 0055: Discover and check laws of a transition system

Status: Accepted for v0.14.0. Extends the [transition-table experiments](0054-mathematical-law-discovery.md)
to typed source models without a supplied safety predicate.

## Decision and boundaries

Read the original isolated `.gt` package; initial and step are mandatory,
allowed optional. Keep the shared transition IR and compiled replay in
`internal/symbolic`, exposing a target-free load path rather than moving the
same interned DAG and its private operators to a second package. No dummy
safety goal. Existing CEGAR still requires a goal. No kernel or syntax change.
All arithmetic wraps, no claims of nonnegativity or absence of overflow.

`verify/discovery` (v) owns the portable schema and bounded search. Field
indices refer to the whole ordered record, not its Int projection. Candidate
terms and guards are sparse, strictly increasing by field. Conjunctions
contain one Bool/enum equality per selected field. A balance records a signed
increment per event. A fixed level is part of each claim; a conditional level
is established at entry, not inferred from inactive initial states. Only a
nonzero observation can be proposed. Discovery and human adoption differ.

`internal/discovery` owns checking against the model. `draft` defines the
expected theorem at each index, with explicit base and preservation (entry
and stay for guarded relations). Planner may change only proof tactics.
Recheck must compare typed declarations to those claims and check actual
proofs without search, auto, sample, externs, imports or Z3. Recheck failure
is not a concrete counterexample. Only the first bad prefix replayed on
emitted Go can establish a reachable loss, including [] at entry. Do not
publish raw states. Non-vacuity requires a replayed active witness. Budgets
and cancellation are cumulative; cutoffs never count as exhaustive or lost.

## Consequences

On the [request model](../../examples/discovery/requests.gt), ranking by
term count and coefficient weight within each set of affected events reduced
43 claims to four, and proof attempts from 86 to eight. This is a preference,
not a proof that discarded observations are equivalent. The reservation
model yielded `pending => current == request - 1`, even without a revocation
guard. The ordinary proofs from these models, guarded allocation, an affine
reset and a parity counter all checked on v0.13.1 without a solver.

## Worker contracts

The following files and matching focused tests have one owner each. Unless
qualified, paths are in `internal/discovery`, m is `*symbolic.Model`, a is
`*analysis`, ctx `context.Context`, w `*v.Work`. Read both `contract.go`
files. Slices are independent; only the parent wires them together.

- A `verify/discovery/linear.go`: `Linear(ctx context.Context, deltas [][]int64, fields []int, w *Work) ([][]int64,error)` returns dense full-width primitive integral directions from exact elimination, not all modular solutions.
- B `affine.go`: `affine(ctx,a,w) ([]v.Law,error)` structural affine copy, offset and reset analysis plus sampled filtering. Do not call A.
- C `guard.go`: `guarded(ctx,a,w) ([]v.Law,error)` infer sparse relation + phase using samples, reject vacuity, prune redundant guards; I confirms witnesses.
- D `balance.go`: `balances(ctx,a,w, exceptions bool) ([]v.Law,[]hypothesis,error)` sparse signed constant flows and ambiguous exceptions. Charge candidates once.
- E `verify/discovery/generators.go`: `ModularDirections(ctx context.Context,deltas [][]int64,fields []int,w *Work) ([][]int64,error)` and `Generators(ctx context.Context,rows [][]int64) ([][]int64,error)` non-unit-safe reduction of like observations.
- F `proof.go`: `plans(ctx,m,l v.Law,index int,w *v.Work) ([]plan,error)` real checked plans, index is position of successful law, full files with package header. Use `draft`, `m.TypeProof`, `laws.CheckProgram`; no failed plans. Return empty on stuck, limit on fuel. Parent selects with J, concatenates, rechecks with G.
- G `certificate.go`: `checkCertificate(ctx,m,claims []v.Law,source []byte) error` binds independent expected `draft` statements to actual typed program, checks every obligation. Also `validateLaw(schema v.Schema,l v.Law) error` for untrusted selections before draft. No reliance on F.
- H `differential.go`: `schema(m) v.Schema`, `compare(ctx,from,to v.Schema,l v.Law,check assess) (compareResult,error)` exact transport incl enum/allow semantics, independent level/transition where possible. Parent validates selection and supplies checker for next model; reverse call for NEW.
- I `replay.go`: `inspect(ctx,a,l v.Law,w *v.Work,open func()(symbolic.Replayer,error)) (reach,*witness,error)` search allowed concrete traces from samples, confirm first actual violation and guard witnesses via shared lazy compiled replayer, budget both search and confirmation. Only open when witness needed.
- J `ranking.go`: `front(plans []plan) []plan` deterministic Pareto costs, `describe(s v.Schema,l v.Law) string` readable equivalent formula including flow, condition and level. No even cancellation.
- K `repair.go`: `suggest(ctx,a,claims []v.Law,event int,w *v.Work) ([]repair,error)` enumerate single ±1 constant update changes that restore all baseline equations; never write source, never claim business correctness.
- L `cmd/go4t/discover_test.go` black-box controls. CLI JSON top-level `verdict`, `laws` ([]v.Law, proved only), `comparisons` ([]compareResult), `repairs`, `metrics`, `exceptions`, `selection` (v.Selection for --require). Results DISCOVERED, NO_LAWS_FOUND, PROVED, PRESERVED, LOST, UNKNOWN, INCOMPARABLE, BOUNDED, UNSUPPORTED. Normal completed discovery exits 0, --check/--require only PROVED, --baseline only PRESERVED. Proof directory contains original .gt, one .proof.gt and evidence.json. --emit-discovery writes diagnostics separately.
- Parent: shared frontend, model analysis/deltas/groups/sampling, budget accounting, binding and publication, adopted selections, CLI coordination, fixtures, docs and verification. `--family all|conservation|affine|guarded|modular|balance`, `--allowed`, `--emit-proof`, `--emit-discovery`, `--check`, `--baseline`, `--require`, `--find-exceptions`, `--suggest-repairs`, `--candidate-limit`, `--proof-limit`, `--guard-limit`, `--max-terms`, `--coefficient-bound`, `--replay-steps`, `--timeout`.

## Acceptance

Run the CLI on previously unannotated models. Compare renamed/noisy controls,
signed wrap, shifted starts, changed transitions, unreachable guards, broken
recovery, stale/weak proofs and budget cuts. An empty required selection fails.
Recheck emitted files with v0.13.1, exercise existing CEGAR, check and explore.
No production imports from research testdata, no release or rollout.
