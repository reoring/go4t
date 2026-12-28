# ADR 0040: Synthesize a decision over a finite observation record

Status: Accepted (design). Extends [0037](0037-finite-law-synthesis.md) for the
[composed controller](0039-controller-composition.md).

## Context and alternatives

A call like `intent(false, true, false)` makes it easy to swap independent
facts with identical types. The existing language already has records and
field projections. The finite [analyzer](../../internal/synth/analyze.go)
originally accepted only Bool and nullary enums; [operands and guards](../../internal/synth/analyze_laws.go)
resolved simple names, and the [emitter](../../internal/synth/emit.go) split
parameters rather than fields.

Do not generate a separate Boolean DSL, rewrite the user's laws into a second
public signature, or expose a flattened positional Go API. Keep the ordinary
record, use a product only inside synthesis, and require the normal checker
to establish the original record laws on the emitted function. No Kubernetes
concept belongs in this extension.

## First supported fragment

The controller recipe supplies these declarations before synthesis. The
application supplies the four [intent laws](0039-controller-composition.md#author-boundary).

```text
type Observation = { suspended: Bool, databaseReady: Bool, secretReady: Bool }
type Intent = Pause | WaitDatabase | WaitSecret | Maintain
synth func intent(o Observation) Intent
```

* Add one new target shape: a single argument of a local, non-generic,
  single-constructor record with nonempty, distinctly named Bool or local
  nullary-enum fields. Allow record shorthand and its explicit named-field
  equivalent. Keep the result scalar. The existing scalar fragment remains
  valid without reinterpretation.
* A record law binds one record of that exact type and calls the target once
  with that whole binder. A right-hand side may be a typed literal, constructor
  or direct field of the result type. A guard is a conjunction of direct Bool
  fields or their negations. Repeated `requires` clauses still conjoin.
  Resolve the binder, field and type before grounding. Do not infer a field
  from its spelling on another binder. A shadowed target is not a call.
* Reject nested or recursive records, optional and payload sums, mixed
  parameter lists, record updates, computed selectors, cross-row equations
  and arbitrary predicates. An enum field can be copied or left irrelevant;
  branching on enum equality in `requires` is **not** in this fragment.
  Type errors remain type errors. An unsupported valid law is never omitted.
* A record denotes the full product. Guards constrain one law, not the
  domain. Do not silently discard a row as operationally unlikely. For
  mutually exclusive situations use a single enum rather than correlated
  flags. IO failures and missing observations are classified outside the
  function; never encode an unread field as `false`.

## Resolution and evidence

1. Preserve `Table.File` and `Table.Target` as the original contract. Add an
   ordered, resolved input layout shared by analysis and emission. An axis
   identifies the parameter, optional field ordinal and name, leaf type,
   domain and stride. A law binder resolves to the corresponding local axes
   even when it has a different name from the target parameter. Diagnostic
   paths use original source names; generated binder names are not identities.
2. Use declaration order, last field fastest, `false` before `true`, and enum
   constructor order. Reuse mixed-radix enumeration and the existing row,
   assignment and expanded-node limits. Check multiplication before allocation.
   A singleton field consumes one position, never a second independent digit.
   Count assignments before guard filtering. Never cap a product by silently
   sampling. A capacity failure is `UNKNOWN`, not a contradiction.
3. Feed each satisfied equation into the existing [row evidence](../../internal/synth/analyze_rows.go).
   A contradictory guard is an invalid contract. Compatible overlap is legal.
   A conflicting row takes precedence over ambiguity elsewhere. Preserve both
   source locations, law names and a named record witness. For an uncovered
   row with multiple results, show at least two alternatives. Never break ties
   using field order or prefer a supposedly conservative default.
4. Emit a normal function on the **record**, splitting on projections and
   dropping equal subtrees. Do not expand Go structs into positional arguments.
   Preserve the original type declarations, signature, guards, equations and
   explicit proof scripts. Extend [statement preservation](../../internal/synth/emit_check.go)
   to compare the ordered field names, types, constructor, binder and projection
   path independently of the row layout. Reordering two Bool fields is a
   contract change, even if the type checker would accept it.
5. For missing proofs, destructure the single record constructor with fresh,
   capture-free binders; refine only unresolved fields needed to close the
   equation. Use the existing checked `match`, `refl` and, for contradictory
   branches, `absurd` tactics. Literals already fixed by a guard must not be
   split again. Reparse the exact bytes and run `types.Check` and
   `laws.CheckProgram` in the standalone environment. A stuck proof fails
   closed. Do not add trusted reductions or turn table enumeration into proof.

The uniqueness argument from 0037 still holds: a record value corresponds
one-to-one to a tuple of its field values and each ground equation constrains
one such tuple. The proof checker establishes satisfaction, not that the
chosen layout or the diagnostics are correct. Test these independently.

## WebApplication acceptance oracle

The table is an independent expectation, not input to the generator. The
three digits are `suspended`, `databaseReady`, `secretReady`, in that order.

| Input | Intent |
| --- | --- |
| `000` | `WaitDatabase` |
| `001` | `WaitDatabase` |
| `010` | `WaitSecret` |
| `011` | `Maintain` |
| `100` | `Pause` |
| `101` | `Pause` |
| `110` | `Pause` |
| `111` | `Pause` |

Four laws over eight valuations cost 32 assignments before filtering, eight
applicable equations and eight rows. Removing `maintain` leaves exactly `011`
open. Dropping `databaseReady` from the `needSecret` guard conflicts on
`000`. Removing `maintain` and weakening that guard together must still report
the conflict. Mapping both available dependencies to `Pause` instead is a
unique policy; the **recipe's** progress law, not synthesis, must reject it.

## Implementation boundaries and checks

* **Shared prerequisite:** `internal/synth/contract.go` defines the resolved
  layout, named witness convention and budget accounting. Keep `Analyze` and
  `Emit` entry points. Agree on the record-shaped source contract before
  splitting work. No new parser mode, CLI command or Go ABI.
* **Analysis:** `internal/synth/analyze*.go` owns record validation, binding,
  guards and row evidence. Exercise renamed binders, reordered fields,
  singleton and enum axes, missing and mistyped fields, repeated guards,
  unsatisfiable guards, unsupported shapes and exact boundary products.
* **Emission:** `internal/synth/emit*.go` owns projection decisions, proof
  construction, preservation and expanded-node bounds. Mutate a field path,
  swap equal-typed fields, remove a guard, and change a branch. The first
  three must fail statement preservation; the last must fail proof checking.
* **Integration:** `internal/recipe` owns the supplied types and mandatory
  library laws, not the finite evaluator. Use `go4t synth`, `go4t check` and
  `go4t build --emit-go` on a standalone fixture. Call the exported Go
  function with named fields for all eight rows and check the negative cases
  above. Re-run the existing scalar and OwnedConfigMap examples unchanged.
  Measure output size and proof cost before considering larger products.

[The CLI acceptance test](../../cmd/go4t/record_synthesis_test.go) generated
and rechecked the source, called the compiled Go export on all eight rows,
and rejected all three incomplete or conflicting variants without output.
[The recipe tests](../../internal/recipe/web_test.go) also rejected a complete
policy that pauses instead of progressing. The existing
[proof limits](0033-proof-branch-fuel.md) and [trust boundary](../laws-trust.md)
remain unchanged.
