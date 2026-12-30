# ADR 0053: Search for a safety proof without enumerating detail states

Status: Accepted for v0.13.0. Experiments against v0.12.0 (`1066b50914`).

## Question

[0052](0052-checked-behavioral-abstraction.md) checks exact behavior only
on a closed concrete graph. Its generation and history experiments instead
proved containment of a hand-written may relation. Can we discover the
relation, refine it when a path is infeasible, and check the resulting
safety argument using the existing law checker?

## Evidence contract

Keep one initial state, deterministic pure detail steps, finite named inputs,
wrapping Int and an independently selected safety predicate. Track its negation
in every projection. Do not require minimality, exact observations or liveness.
A relation may contain extra edges. An unproved exclusion cannot remove an
edge from a certified relation. An abstract trace is a diagnostic; report a
violation only after concrete replay from the actual start, respecting inputs
and checking the first unsafe prefix. A failed proof is not a reachable trace.
A cutoff is not safety. An inconclusive elimination must retain alternatives.

- Route A: verify start inclusion, containment of every allowed concrete step,
  and reflection of safety. Close the same finite relation from its start and
  check all reached blocks. Never infer coverage of a different table.
- Route B: pull the reached blocks back through the projection. Simplification
  may change the candidate region. Check base, preservation and implication
  to the original requirement directly, as in [0047](0047-inductive-invariant-verification.md).
  This proves no claim about the intermediate may relation itself.

## Independent fixtures and ownership

All experiments are in `cmd/go4t/testdata/symbolic`, package `symbolic`,
with `contract_test.go` as the common harness. Use the unchanged sibling
`abstraction/{cegar,generation}/model.gt` and `induction/delivery.gt` as
controls. The generation trial fixes `initial(0)`, compares both settings of
`faulty` and uses `project(s,true)` to exchange results. Classify unsafe
first, then sent, then authorized pending equality, else Clear. Include all
five blocks even when unreachable. `eventNames` follows the source order.
No producer may call a different producer to infer edges.

- A `may*_test.go`: derive transfer from typed detail code for history and
  generation; compare independent and correlated outputs. `nativeMay(t
  *testing.T, faulty bool) relation` returns the correlated generation result.
- B `eliminate*_test.go`: remove individual or grouped destinations only
  after ordinary proofs. `proofMay(t *testing.T, faulty bool) relation`.
- C `refine*_test.go`: distinguish source guard extraction from new predicate
  preimages, concretize and refine; test lack of progress and budgets.
- D `extract*_test.go`: extract and simplify a region for delivery, generation
  and history; `checkRegion(t *testing.T, reached []block)` checks the healthy
  generation pullback with ordinary laws on the original functions.
- E `scale*_test.go`: vary independent irrelevant fields and Int widths in
  fixed finite control models; measure actual work separately from domain size.
- F `controller*_test.go`: UID/version, cached reads, delayed effects, restart,
  loss and reuse controls. A model experiment, not real Kubernetes evidence.
- G `evidence*_test.go`: independent statement binding and negative controls
  for both routes, including a missing nondeterministic successor and a
  different subject. Reject replay of a spurious path as a concrete failure.
- H `solver*_test.go`: `solverMay(t *testing.T, faulty, hybrid bool) relation`;
  QF_BV witness replay, compare full vs filtered queries and unknown handling.
  No solver verdict is an ordinary law proof.

The parent compares the four producers, validates coverage on emitted
controls including wraparound, replays failures, and passes the resulting
healthy regions to D. Run `go test -count=1 -v ./cmd/go4t/testdata/symbolic`
with Z3 on PATH. No production code depends on these experiments.

## Non-inductive control

The generation guard in [0052](0052-checked-behavioral-abstraction.md) already
enforces safety at delivery. It cannot show why strengthening is needed.
In `reservation/model.gt`, Issue records the next generation and Advance
cancels the reservation. Deliver uses it without comparing generations.
Check that safety alone fails induction, then pass C's derived comparison
to D. Compare the exact reachable DNF with a shorter safe closed region:
newly admitted states must also preserve the region on every event.
Replay the missing-cancellation mutation, success, revocation and signed
wraparound. Check the resulting original model and ordinary laws without
a solver, separately from any solver-assisted discovery. A new predicate
alone does not establish progress: test the old path and its projected
states, not just its event names.

## Decision after experiments

The reservation experiment recovered `current + 1 == request` by substitution,
generalized six cubes to seven and checked a four-literal region on the
unmodified compiler. The 21-edge solver relation and 22-edge native relation
yielded the same safety proof, even though ordinary containment for the
tighter graph remained open. Choose Route B for `prove --engine cegar`.
Never interpret a search result as a proof. A requested Route A is an
additional gate; no simulation claim follows from a direct proof. Simulation
only needs coverage on the closed reachable blocks, with unconstrained
successors elsewhere. A disabled event is not a successful step.

## Production contracts and ownership

`internal/symbolic/contract.go` defines the compiler boundary; `v` below is
`verify/symbolic`. All helpers are in internal/symbolic unless noted. `ctx`
means context.Context, `m` *Model, `active` []Predicate, `w` *v.Work. Event
indices are zero-based. Keep bit 0 = !target, first block = actual start.
No production imports of fixture code, no solver-backed final proof or new
trusted reduction. Honor cancellation, use cut(reason) or wrap v.ErrLimit
for budget cuts. Everything else must fail closed. No bit mask for field
indices: support at least 100 unrelated fields. Run focused go tests on
both supported toolchains; cross-check against A–H and renamed controls.

- A `load*.go`, `lower*.go`: `load(ctx, req Request) (*Model,error)`. Resolve
  pure entry points; construct interned typed scalar DAGs from the original
  functions per event. State update expressions always read incoming fields.
- B `predicate*.go`, `substitute*.go`: `render(m,x *Expr,binder string) string`
  (m is *Model), `simplify(m,x *Expr) *Expr`, `postExpr(m,x *Expr,event int)
  *Expr` (substitute only), `candidates(ctx,m,active,path v.Trace,w)
  ([]Predicate,error)`. Backward allowed preimages, source/hint atoms, frame
  dependencies, stable order, no duplicate active predicates.
- C `native*.go`: `nativePost(m,active,relational bool,w) v.Post`. Compute
  guarded updates using the typed DAG; conservative if undecided. Preserve
  equality atoms and branch correlations. Return disjunctions of cubes.
- D in verify/symbolic `reach*.go`, `refine*.go`: `Explore(ctx,start uint64,
  width,events int,post Post,w *Work) (Search,error)`, `Survives(ctx,old Trace,
  oldWidth,newWidth int,start uint64,post Post,w *Work) (bool,error)`. Lazy
  BFS, counts cumulative including trials, no truncation as closure. Use
  all possible lifts of the previous block path. Parent controls iteration.
- E `replay*.go`: `newReplayer(ctx,m) (Replayer,error)` emits and builds a
  private original model once. Re-evaluate each submitted event word in a
  fresh process, validating transport. No reflective simulation as evidence.
- F in verify/symbolic `region*.go`: `Regions(ctx,g Graph,w *Work)
  ([]Region,error)` deterministic CNF candidates from closed safe graph,
  small first, include exact fallback. Plus `ClosedSafe(ctx,g Graph)
  ([]uint64,error)` greatest safe subset of a supplied closed domain.
- G in laws `symbolic_search*.go`: `SuggestSymbolicProof(ctx context.Context,
  p *types.Program,name,prefix string) (ast.Tactic,int,*types.Error)`. Like
  SuggestInductiveProof but split Bool expressions, enum constructors and
  record fields, not Int values. No checker changes. Plan on private draft.
- H `certificate*.go`, `proof*.go`: `certify(ctx,m,region string) Proof`,
  `recheckProof(ctx,m,region string,source []byte) Proof`. Parent supplies
  an expression on s including target; generate independent ordinary laws,
  bind typed propositions, recheck exact proof source. Use G only in certify.
- I `simulation*.go`, `eliminate*.go`: `simulate(ctx,m,predicates []string,
  graph v.Graph,w) Simulation` (rendered on s; validate inputs and use actual
  target, checked original events, closed graph). `exclude(ctx,m,active,
  from uint64,event int,targets []uint64,w) (bool,error)` proves a whole set
  of proposed cuts with a single ordinary law. Unproved cuts never count.
  Recheck Simulation via the same fixed graph checker, not a search.
- J `smt*.go`: `hybridPost(m,active,native v.Post,w) v.Post` use existing
  verify/smt on remaining uncertain cells. Never eliminate on UNKNOWN;
  reject inconsistent witnesses. Parent handles explicit missing solver.
- Parent owns integration, refinement selection, confirmation, region
  rendering, CLI and atomic artifact publication, independent recheck and
  documentation. Only D charges abstract state/edge work, B candidate work,
  J query work, I simulation/exclusion attempts, parent replay and Route B.
