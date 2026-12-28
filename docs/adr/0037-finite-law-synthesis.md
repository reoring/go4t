# ADR 0037: Synthesize a finite decision from its laws

Status: Accepted (design).

## Context

A function that always returns `false` satisfies “never publish after
revocation”. Proving that law for one implementation cannot tell us whether
we forgot to specify when publication must succeed. We want both a checked
implementation and a concrete question to answer when the policy is incomplete.

Today a [law](../../SPEC.md#65-laws-and-proofs) has no runtime representation.
Keep that rule. Synthesis produces an ordinary function **before** normal law
checking and Go generation. It is not a proof tactic.

## Interface

```text
package publish

synth func canPublish(ready Bool, revoked Bool, confirmed Bool) Bool

law revokedNeverPublishes(r Bool, c Bool) { canPublish(r, true, c) == false }
law notReadyNeverPublishes(v Bool, c Bool) { canPublish(false, v, c) == false }
law unconfirmedNeverPublishes(r Bool, v Bool) { canPublish(r, v, false) == false }
law readyPublishes() { canPublish(true, false, true) == true }
```

```sh
go4t synth policy.gt -o generated/publish.gt
go4t check generated/publish.gt
go4t build --emit-go out --package publish generated/publish.gt
```

The first command returns a standalone library: the original package, types
and law statements, a normal `func` in place of `synth func`, and checked proof
scripts. For example, `ready && !revoked && confirmed` implements the table;
that particular spelling is not a contract. No solver or synthesis table is
needed at runtime. The last two commands are the existing public interfaces.
`build` alone does [not check proofs](../cli.md).

Recognize `synth` contextually before a top-level `func`, not as a reserved
identifier. An unresolved signature is not a callable implementation. Normal
checking and compilation must reject it with a pointer to `go4t synth`, never
supply a zero result. Keep source and generated packages separate. Emit to
stdout unless `-o` is given; refuse to overwrite the input. Check the exact
bytes before publishing, replace a destination atomically, and leave it
untouched on failure. Build pipelines must stop on a failed generation, not
consume stale output.

## Which laws determine a function?

Start with one file, one monomorphic pure target, and at least one law. The
input domain `X` is the product of the parameter types; the result domain `Y`
is one type. Both use only `Bool` and nonempty local enums with nullary
constructors. Zero parameters give one input, the empty tuple.

The first fragment accepts universally quantified equations `f(a1,…,an) == b`.
Each argument and the result is a typed law parameter, Boolean literal or
constructor. Parameters may repeat, be permuted or be pinned by a literal in
an argument position. Optional `requires` clauses are conjunctions of Boolean
parameters or their negations. A guard applies to that law only; it does not
remove inputs from `X`. Reject an unsatisfiable guard as an invalid contract,
not as success. Preserve explicit checked proofs; reject `sample(N)`.

Reject imports, other functions, custom instances, unsupported declarations
and any other law shape in this input rather than ignoring them. In particular,
`f(f(x)) == x` couples different rows: independent choices would be unsound.
Check such additional properties on the completed library, not as synthesis
constraints. No integer samples masquerade as a complete type.

## Algorithm and evidence

1. Resolve types and binders, retaining the source span of each law. Use
   `false, true`, constructor declaration order and left-to-right parameter
   order throughout. Never derive a domain from the literals in the laws.
2. Stream each law's parameter assignments. For every satisfying assignment,
   record the required `(input, result)` with its law and bindings. A row
   needs only its first requirement and the first disagreeing witness.
   Compatible overlaps are harmless; there is no first-match precedence.
3. Inspect the **whole** input domain. A disagreement proves `CONFLICT` even
   if another row is open. Otherwise a row with no requirement admits all of
   `Y`. If that gives two choices, report `UNDERSPECIFIED`; a singleton result
   type needs no arbitrary choice. Never infer a default or a priority.
4. For a unique table, split on parameters in declaration order. Collapse
   identical subtrees and emit ordinary exhaustive `match` or `if` expressions.
   Generate missing proofs by [case analysis](0018-tactics-absurd-and-case-analysis.md)
   on parameters not already fixed by the guards. Close concrete cases by
   `refl`; no contradictory branch is needed for a guard-pinned Boolean.
   Do not silently replace an author's proof, weaken a guard or add axioms.
5. Reparse and type-check the emitted file. Require a one-to-one match to the
   original signatures and law statements, including guards, modulo formatting
   and the new function body. Run the ordinary [law checker](../../laws/laws.go)
   on that program. Only then return `SYNTHESIZED`.

Why this works: each ground equation constrains exactly one row. The set of
satisfying total functions is the Cartesian product of the allowed results
per row. An empty factor makes the product empty. If every factor is nonempty,
two choices in one row give two distinct functions; all singleton factors give
one behavior, not necessarily one expression. No search over function bodies
is necessary.

The table analysis is responsible for coverage, uniqueness and negative
reports. The checker independently establishes **satisfaction**, not uniqueness
or the accuracy of a diagnostic. A faulty optimizer must not be able to make a
false law pass. No new rule enters the [trusted base](../laws-trust.md).

## Outcomes and limits

Only `SYNTHESIZED` exits zero. These are synthesis outcomes, not new
[verification verdicts](0036-verification-boundaries.md). Diagnostics go to
stderr, never into generated source.

| Outcome | Required evidence |
| --- | --- |
| `SYNTHESIZED` | Complete unique table and all original laws proved on the emitted program. |
| `UNDERSPECIFIED` | Complete consistent analysis; one input and two legal results. |
| `CONFLICT` | One input with two incompatible grounded equations, both source locations and bindings. |
| `UNSUPPORTED` | A well-formed construct outside the fragment, with its location. |
| `UNKNOWN` | Incomplete analysis, resource limit or failed candidate proof; identify the stage and retain the diagnostic. |

Parse, type, invalid-contract and file errors remain ordinary errors. Never
publish partial source. Bound input rows, total law instantiations and emitted
nodes separately, using checked counters before allocation or expansion.
Keep [proof fuel](0033-proof-branch-fuel.md) unchanged. Reaching a limit is
not evidence of conflict or ambiguity. No fallback to sampling.

## Ownership and alternatives

* The front end owns signature-only parsing and name/type resolution. Keep
  unresolved targets out of normal executable programs. `internal/synth` owns
  the finite contract, row evidence and deterministic candidate construction;
  it has no Kubernetes, filesystem or Go execution dependency.
* `cmd/go4t` owns flags, diagnostics and publication. Reuse the normal parser,
  formatter, type checker, proof checker and Go exporter. As in
  [freshness](0035-freshness.md), generated proofs are checked, not trusted.
  [Finite verification](0028-finite-domains.md) enumerates Go mirrors of
  already built functions; synthesis needs source types before those exist.
* Returning the first satisfying program hides gaps. Picking the shortest one
  makes incidental syntax a policy decision. General relational synthesis or
  SMT would need a different completeness argument. Defer both, as well as
  records, recursion and temporal strategies. A [controller library](0038-controller-recipes.md)
  can compose small finite policies without those extensions.

## Implementation contracts

* Front end and analysis: `internal/synth.Analyze(source string) (*Table, error)`
  owns the synthesis parse mode in `parser`, validation, budgets and evidence.
  `Table` in `internal/synth/contract.go` is immutable after analysis. Return
  errors with positions and the applicable outcome; never a partial table.
* Candidate and acceptance: `internal/synth.Emit(t *Table) ([]byte, error)`
  owns decision and proof generation, statement preservation and checking
  exact output bytes. It depends only on the table and the existing compiler.
* CLI integration owns reading input, calling both stages, publishing and
  exercising the export. Initial independent limits are 16,384 rows, 65,536
  ground assignments and 131,072 generated nodes; reconsider using actual costs.

## Acceptance and cost

`TestAnalyzePublication` counts eight rows, thirteen ground equations and
one positive row. `TestSynthesisPublishedGo` checks all eight through the
generated Go export. Remove `readyPublishes`:
`(true, false, true)` must admit both results. Instead add a law demanding
`true` for `(true, true, true)`: report the conflict with revocation. Do both:
the conflict wins. Reorder laws without changing the decision.

Also test repeated parameters, an uncovered guard complement, a contradictory
guard, a singleton enum, an added constructor, a coupled law, every limit and
an untouched old destination on failure. Mutate a generated branch and remove
a law separately: the proof gate and the statement-preservation gate must each
reject their mutant. Recheck emitted source with `go4t check`, then call the
Go export on every input against an independent expected table.

The table costs one slot per input, exponential in the number of Boolean
parameters. In the publishing example the generated body needs three binary
splits and the four proofs have thirteen concrete leaves in total. Each
controller specialization synthesizes just two input rows from two closed
laws (one decision split and two `refl` leaves). The five-way observation
split belongs to the reusable recipe and does not multiply synthesis work.
`TestEmitExpandedNodeLimit` shows why the expression size alone cannot bound
the cost of printing a proof.
