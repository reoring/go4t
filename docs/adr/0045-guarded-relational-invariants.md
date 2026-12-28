# ADR 0045: Guarded projections and relational invariants

Status: Accepted for the flat Boolean synthesis profile of ADRs 0043–0044.

## Context and decision

Sixteen claims over twelve flags consumed the entire 65,536-assignment
allowance before testing a single guard. The same checked library could warn
that a narrow premise had no witness in 128 attempts. Neither is a proof
failure. A permission relation and a recovery tuple also had to be decomposed
outside the compiler, losing the original statement as a checked artifact.

Keep the full table, the defining-assignment budget, planning and all proof
limits. Do not raise limits, add a solver, infer raw facts or alter `auto`.
Use one original-stride Boolean cube per claim: resolve and deduplicate signed
fields, reject contradiction, and charge exactly `rows >> popcount(fixed)`
before solving. This is a conservative upper bound on diagnostic leaves, not
a reason to visit each row. A claim with no guard still pays for all rows.
Report `premises` as the full satisfying count and `examined` as the number of
representative input classes inspected, never as a count of proved inputs.

After freezing the checked definition, validate its actual body against the
whole table once. Restrict the decision by the guard; branch only on unresolved
reads (including the property itself). Equal residuals may be merged for
diagnostics. A terminal class represents all completions of its free bits.
Retain the least failing original row, including proof-only inputs. Replay it
without assumptions using the ordinary evaluator before reporting a violation.
Neither counting nor projecting accepts a proof. Emit ordinary exhaustive
splits and `refl`, preserving authored scripts, functions, and statements;
check the frozen program, independent obligations and final bytes as before.

Allow local specification functions with one expression, no recursion,
imports, effects or calls to the decision. A guard helper takes the record
and conjoins signed fields. A permission helper takes the record and enum
result and matches that result exhaustively; arms combine fields and Boolean
literals with `!`, `&&`, `||`. A predicate applies it to the record and the
target on that record. A recovery law compares a tuple of target calls to a
tuple of result literals. Each call may set named fields to Boolean literals;
updates are simultaneous and local to that call. All calls share the same
original binder. No temporal progress or interaction with the outside world
is implied. These helpers cannot fill gaps or select a plan. In ordinary
checking, construct a concrete witness for supported Boolean conjunctions and
check it against the real precondition; otherwise keep bounded diagnostics.

## Integration contracts

* Analysis keys `Table.claims` by original declaration identity, not spelling,
  so an unrelated law cannot borrow a premise. `claimPlan.guard` is the
  resolved cube, including a guard helper if present. For existing simple
  claims `updates` is nil. For a relation, `predicate` points to the original
  helper, `updates` contains one empty cube, `expected` is nil. For a tuple,
  `predicate` is nil and `updates` and `expected` are parallel slices. Retain
  every helper as a normal declaration. Only the target has an absent body.
* Projection owns `inspectClaim` for simple claims. Use `decisionReader` on
  the frozen tree. The common `residual` stops at a free original stride.
  Proof generation still follows actual eliminators, not a compressed verdict.
* Relational refinement owns `(*emitter).relationProof(t *Table, d *decisionReader,
  law *ast.LawDecl, plan claimPlan, r *ObligationReport, generate bool)
  (*ast.ProofDecl, error)`. Populate counts and diagnose even for authored
  proofs. Share one validated reader across claims. Call
  `confirmClaim(t, d.root, law, input, actual, rhs)` for violations,
  using `false`/`true` for predicates or `(A, B)` strings for tuples. Bound
  both search and emission. Never draw proof assumptions from another claim.
* The checker owns exact premise diagnostics, not acceptance. Integration owns
  frozen validation, ordinary ground replay, evidence, docs and acceptance.

## Consequences and acceptance

A twelve-flag control has 14,542 satisfying assignments across sixteen
claims, not 65,536. An additional one-flag guard adds 2,048. Compare projected
results and first counterexamples against exhaustive input order, including
unused fields, signed duplicates, incompatible updates and cuts. Check a
seventeen-claim model directly, compare all four alternatives and recovery
triples to an independent model, and retain gap, conflict and incorrect-output
mutations. A later, separate decision would be needed for nested observations,
semantic equivalence of arbitrary helpers, or symbolic defining coverage.

## Measured consequences

On Go 1.27.5 linux/amd64 without Z3, all three twelve-flag model variants
passed `synth --plan auto` and standalone `check` with generated proofs and
no warnings. Each validated the frozen decision on all 4,096 rows. The
capacity flag remained in the contract but was not read by the decision.

| Claims | Satisfying assignments charged | Diagnostic representatives |
| --- | ---: | ---: |
| Sixteen control claims | 14,542 | 31 |
| Control plus one more single-flag requirement | 16,590 | 32 |
| Fifteen focused claims, one permission predicate and one recovery tuple | 18,639 | 54 |

In the last variant, the permission predicate covered 4,096 inputs in 23
classes; the recovery tuple covered two capacities in one class. These
counts do not measure normalization steps or predict execution speed.
The compiled candidate agreed with the previous model on 1,024 observations;
the other 3,072 flag combinations used an explicit extension of that oracle.
The permission sets matched on 1,024 × 4 alternatives and the recovery
conditions on 2 × 4³ triples. A gap, a conflict, two wrong decisions, a
changed permission arm and a reordered recovery result were all rejected.
This is model evidence, not equivalence to a deployed Go implementation.
