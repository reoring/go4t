# ADR 0053: Search for a safety proof without enumerating detail states

Status: Experiment against v0.12.0 (`1066b50914`), not a new CLI or proof rule.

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
