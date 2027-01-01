# ADR 0066: Check a synthesized scalar function in memory

Status: Proposed for integration, Phase 5.2. Builds on [typed requirements](0065-synthesis-frontend.md) and [independent obligations](0044-independent-obligations.md). No new CLI success path, disk format for bundles, release decision or trusted proof rule.

## Context and decision

The research experiment at `020d6d7400797395c11a840f786008f91aae0888` exhibited a checked path from three laws to maximum and a counterexample to choosing freely on each input of a symmetric function. It also provided its own input parser, guessed signatures, installed a temporary body, and mixed exploration with publication. Do not ship the research command. Keep the ordinary finite API, typed source, checker and [verification boundaries](0036-verification-boundaries.md); integrate only the bounded scalar path.

`internal/scalarsynth.Synthesize(ctx, input, depth)` takes a checked `*synth.Input` and returns either a complete `*Result` or nil and a scoped failure. The result contains ordinary checked go4t source, serialized Expression IR v2, an equivalent standalone definition when available and the actual discharged obligations. No implicit selection of engines. Saving and independently rechecking a bundle belong to Phase 5.3.

## Contracts

- The driver projects one monomorphic signature and the resolved original conditions to a definition, separate invariants and authored proofs. Bind by position and target identity. Each `spec` clause still has one local result, expanded to the same call only for ordinary proof and inference. No solver on the editor path. Only total signed, wrapping 64-bit arithmetic and Boolean operations are admitted. No import, helper, partial operation, nested call or sampled proof may disappear during lowering.
- `selectBody` sees only the definition and selection policy. Search shallow decision trees (depth 0–3, at most 64 input rows); each counterexample restricts the legal outputs, not an arbitrary satisfying model. Treat swapped inputs together. A certified total implementation establishes existence before a second possible behavior can establish ambiguity. Give a concrete distinguishing input or a reason for an inconclusive search. Bound search independently of the solver timeout.
- `deriveSpec` may return a standalone specification only after parsing and checking the emitted bytes and proving both directions against the definition, including the diagonal and the two orders of a swapped input. Keep the original relational laws when no equivalent pointwise spec exists. Inferred facts are not extra assumptions.
- `certify` freezes the body and checks the original statements before checking independent requirements on it. Reuse structural statement comparison and the native law checker. Never ask the learner for a replacement after an invariant fails. A violated independent requirement needs a replayed concrete witness, not just a satisfiable solver query.
- The driver checks the reparsed emitted body against independently decoded IR on the entire argument domain. Two implementations permitted by `any` are not interchangeable after selection. Discharge only the actual queries recorded for the successful result. The solver and each translation remain assumptions; passing `check` does not prove uniqueness or IR equivalence.

## Reproduction boundary

The only entry is a Go API inside this module. Parse with `parser.ParseSynth`,
type the resulting document with `synth.CheckInput`, then pass that non-executable
request to `scalarsynth.Synthesize`. `Result.Checks` contains solver queries
with a claim kind and subject, not replay instructions or an assertion of
authorship. `Result.Source` contains the ordinary program and proof scripts.
The on-disk bundle and read-only verification commands are a separate
[Phase 5.3 contract](0067-scalar-bundle-recheck.md).

The first implementation admits one to three `Int` inputs and an `Int` or
`Bool` result. Function and argument names follow Expression IR v2's portable
`[a-z][a-zA-Z0-9]*` spelling. A pointwise law may repeat one tuple of
arguments in any consistent binder order. The additional relational form
is an unguarded swap equation for two `Int` arguments and an `Int` result.
Two different calls are never equated merely because they share a name.

The learner tries input values, zero, pairwise sums, negations and signed
extrema (or both Boolean constants), with signed comparisons as branch tests.
The depth bound is 0–3. The row mask holds 64 examples; a swapped pair uses
two slots. Search is also limited to 1,048,576 tree visits across refinements.
A full-sort contradiction at an input differs from an empty set of grammar
leaves at that input. Only the former justifies `CONFLICT`.

To exercise the scalar gates, put Z3 4.13.4 on `PATH` and run
`go test -count=1 -v ./internal/scalarsynth`. Solver-dependent tests skip
if Z3 is absent; a run with skips is not evidence of scalar acceptance.
Keep `go test ./internal/synth` and the finite and native CLI checks runnable
without installing Z3.

## Acceptance

Use reordered maxima and minima, a non-unique symmetric choice, guarded Boolean and arithmetic functions, and mixed law/spec inputs. Re-read a derived spec as the only input. Remove a statement, change a guard, replace a proof, swap IR arms and substitute another legal projection; reject each change. Exercise conflicting requirements beside an unconstrained row, `abs` at the minimum Int, a depth limit, unsupported operations and missing Z3. Run finite and native synthesis without Z3. A missing solver or exhaustion must not be reported as a proof, an inconsistency or a concrete counterexample.
