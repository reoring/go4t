# ADR 0046: Check what facts preserve and replay model failures against Go

Status: Accepted for implementation in v0.6.0. Not available in v0.5.0.

## Context

A decision can agree with the old Go return value on every declared input
while its observations lose information needed to state an independent
requirement. A safe state machine can also assume that a pending operation
has been fenced without showing that the receiving system enforces the fence.
These are different gaps. Neither is a reason to change the proof checker.

* [Native synthesis](0041-native-go-synthesis.md) checks every finite core row
  and the original **return value** on the raw domain. The [raw harness](../../internal/gobridge/native.go)
  recomputes facts for coverage; it does not establish their meaning.
* [Guarded invariants](0045-guarded-relational-invariants.md) deliberately
  preserve the full record, including fields unused by the decision. They
  cannot recover a distinction already lost when constructing the record.
* [Exploration](0029-exploration.md) checks a finite model. `--replay` and
  `--save-test` run the model, not the application. The [lifecycle example](../../examples/verified-lifecycle/lifecycle.gt)
  explicitly assumes authorization at the effect, not merely at a prior read.
* [Freshness](0035-freshness.md) checks interference under supplied summaries.
  It does not validate those summaries or a receiver's behavior after send.

## Scope

Add one optional versioned JSON contract (`--contract FILE`) to native
`synth --against` and `explore`, and a small Go test API for replay. No
new `.gt` syntax, external process launcher, persistent service, solver,
Kubernetes dependency or change to unflagged commands. Keep
[ADR 0036](0036-verification-boundaries.md) and `verify.Verdict.Success()`.

The unit of evidence is a **claim about a subject in a scope**, not a green
run. A contract belongs to one command target. A receipt binds one contract
claim, one subject snapshot and one observation to its scope. A replay
refers to a source counterexample and a separately identified target build.

## 1. Check the projection before trusting it

Use the [retirement fixture](../../cmd/go4t/testdata/retirement/retirement.gt)
with the existing `--against`, `--func`, `--domain` and `--emit-go` flags.
A proposed contract for that fixture is:

```json
{
  "version": 1,
  "target": "decide",
  "projection": [
    {"id": "head-identity", "stage": "next", "fact": "sameHead",
     "expect": "x.previous == x.revision"},
    {"id": "has-prior", "stage": "next", "preserve": "x.previous != \"\""}
  ]
}
```

Let `D` be the existing raw product, `P(x)` the **entire** named stage's
Boolean input vector before planning, and `q(x)` an independently specified
Boolean observation of the raw input. Every projection entry selects exactly
one obligation:

| Form | Obligation on D | Witness |
| --- | --- | --- |
| `fact` + `expect` | `P(x).fact == q(x)` | One raw input and both values |
| `preserve` | `P(x) == P(y)` implies `q(x) == q(y)` | Two raw inputs, the common row and opposite answers |

The second check asks if **some** predicate of the facts could express the
observation. It does not require a field named after it. It accepts an
inverted encoding that the first check would reject. Do not compare just
the returned action or the final truth of a proved implication: both can be
constant even when applicability differs. Do not suggest a unique missing
field from a differing pair. Report the distinguishing raw paths.

Bind `q` separately in the existing raw expression fragment (`x`, flat
fields, typed constants, equality, inequality, `!`, `&&`, `||`). No calls,
projected values, results, or references to other claims. Apply the domain
coverage rules to comparisons in both the binding and the contract. A
constant observation on the supplied domain is valid but report its true
and false counts. Two identical author-written specifications can share a
mistake; go4t cannot establish that the requested meaning is the right one.

### Execution and ownership

1. `internal/nativebind` resolves the contract against `native.Plan`, with
   exact stage aliases and axis names. Do not infer a contract from `fact`
   directives or modify the stage, `yield`, input domain or decision plan.
2. Keep the original unmodified candidate and `CompareRaw` as the return
   oracle. In the **same** private overlay, generate a test-only copy of the
   emitted wrapper by parsing `candidate.Source` and redirecting each known
   core call to a typed recording proxy. Capture actual positional arguments,
   forward them to the same core and return the unchanged result. Require
   exactly one call per stage in order. Cross-check the copy's return against
   the original candidate and its recorded rows against `_go4tRowN` for each
   input. A broken probe is `UNKNOWN`, not a property counterexample. Never
   replace the production candidate with an instrumented one.
3. `internal/gobridge` evaluates each `q` on the original `x` in the typed
   Go harness. For `preserve` keep the first ordinal and Boolean per complete
   row and claim. On disagreement reconstruct the first input by mixed-radix
   ordinal; rerun both inputs and confirm the collision. Confirm one-input
   mismatches similarly. Use existing raw order, then contract order. This
   finds the earliest second row, not a minimum edit distance. Never collect
   all input pairs. For `N` raw rows and `K` observations the grouping work
   is `O(N*K)` with at most `sum(min(N, stage rows))` entries over preserve
   claims. Preflight checked products: proposed caps 64 claims, 16 million
   claim evaluations and one million representative slots per run. Overflow
   or excess is `BOUNDED` before allocating. Existing limits still apply.
4. `internal/verification` validates the private report, expected counts,
   stage identities and witnesses. `internal/nativesynth` alone decides
   publication. Retain any independently completed raw comparison even when
   a projection fails. Once a mismatch is found retain the witness, stop
   that claim and continue raw comparison; never label an unfinished check
   exhaustive. A failed required projection blocks the review directory.
   `EXHAUSTIVE` covers **only D**, including only listed strings and integers.

A decisive regression is a raw `full` flag which never changes the action.
Dropping it passes return comparison but violates `preserve: x.full` when
both values collapse. Retaining it only in the input record must pass even
when the planner never tests it. A separate regression swaps two otherwise
unused axes in the wrapper: the probe must detect its disagreement with the
binding instead of blessing the reconstructed row.

## 2. Make external dependencies explicit, not axioms

A second proposed contract, for `explore MODEL --invariant safe`:

```json
{
  "version": 1,
  "target": "safe",
  "assumptions": [
    {"id": "receiver-fence", "event": "Arrive",
     "statement": "A write sent under an older grant cannot be accepted after the fence.",
     "evidence": {"test": "TestRejectStaleWrite", "build": "receiver-2", "scope": "isolated-api-v1"}}
  ]
}
```

A contract targets the selected function or invariant. An assumption is a
named external statement about that result. An optional `event` (explore)
or `stage` (native) locates the dependency, not a condition permitting a
check to be skipped. Reject missing targets, duplicate IDs or JSON keys,
unknown fields, invalid selectors, unsupported versions, empty statements,
empty contracts and projection entries on `explore`. Never treat assumptions
as `requires`, prune transitions, provide lemmas, or infer a complete list
from field names. No contract means **untracked**, not assumption-free.

For opted-in runs add a separate `contract` section to the normal report:
version, subject digest, contract digest, tool version, target, scope,
projection results, dependencies and an adoption gate. Bind the exact
contract bytes and a deterministic, length-delimited manifest of logical
paths and content for the selected source closure, build configuration,
selection, domains or event alphabet, invariant and limits. Include the
native reference and candidate digests where applicable. Exclude transient
paths and timestamps. Unknown or changed inputs cannot reuse prior evidence.
Store no credentials or live resource payloads. Use synthetic domain data.

* Each declared dependency starts `OPEN`. A version-1 observation receipt
  names `subject_sha256`, `contract_sha256`, `assumption`, `test`, `build`,
  `scope`, `outcome` (`SUPPORTED` or `REFUTED`), `artifact` (a sibling
  filename, not a URL, symlink or directory) and `artifact_sha256`. Use
  lowercase hex digests and immutable build identifiers, not moving branch
  names. Exclude receipt files and observations from the subject digest:
  recording evidence must not invalidate the subject. The optional
  `evidence` object pins the expected test identity, build and
  scope for dependencies intended to receive evidence. Without these pins
  a dependency stays open. Match all pins and verify artifact bytes; never
  accept a status supplied inline in the contract. Use explicit repeated
  `--receipt FILE` with `--contract` only. No shell commands in manifests.
* A trusted test author is responsible for the observation and its meaning.
  Hashes detect mix-ups, **not authenticity**. A finite passing experiment
  is `SUPPORTED` in its recorded scope, never a theorem. Wrong snapshot or
  scope is `STALE` and cannot satisfy a requirement. Malformed evidence is
  invalid. A matching refutation dominates supporting observations and stays
  visible even if another check failed. Never use last-writer-wins.
* A receipt for an undeclared ID is invalid. A stale receipt does not negate
  a current observation; report it separately. If there is no matching
  observation, report `STALE` when obsolete receipts exist, otherwise `OPEN`.
* The model verdict remains visible even when the gate fails. Gate `READY`
  requires every requested proof/comparison to succeed and all declared
  dependencies to be supported in scope. Otherwise `BLOCKED` with reasons;
  invalid input fails before execution. Exit zero only if the existing
  verdict succeeds **and** the opt-in gate is ready. Blocked native runs
  publish no candidate. They still emit the report and digests on stdout so
  the caller can gather evidence and rerun. No new `PROVED` subtype.

`internal/contract` owns strict parsing, identity matching and a pure gate
reducer. Each engine owns its verdict. The CLI loads files, rechecks the
snapshot and publishes once. A replay of a specific trace must not silently
close a universal external assumption.

## 3. Replay against an implementation, not another copy of the model

Retain the current model-only `explore --replay` and `--save-test`. Opted-in
exploration failures also include the ordered alphabet, invariant ID and
trace identity bound to the model snapshot. An explicitly empty trace
represents an unsafe initial state. Validate every event, including suffixes,
before invoking application code. A legacy report without provenance remains
usable for model replay, not for attributed implementation evidence.

Add a Go test helper alongside `explore.Replay`, not a CLI plugin. The
application owns a test adapter with `Reset(ctx)`, `Apply(ctx, event)` and
`Observe(ctx)` operations and a declared event vocabulary. The runner owns
ordering, deadlines and prefix accounting. The test owns a named independent
safety predicate on the observed value and cleanup. Bind the test, adapter
build, predicate ID and target version separately from the source model.
The runner never interprets a Go command from JSON, reads live credentials,
or serializes the observed value by default.

1. Use `explore --replay` with the source contract and original model to
   reproduce the same invariant failure at the exact violating prefix. The
   Go helper consumes the original and replay reports and requires matching
   subject, contract, alphabet, event list and `COUNTEREXAMPLE`. The model
   replay's own nonzero exit is expected. Reject unknown events, duplicate
   mappings and a missing
   observation point. The full model alphabet must have a unique mapping.
2. Reset the test fixture and inspect its initial state. Apply each event
   once in order and inspect after each application, including repeated
   states. A delayed send enqueues work; arrival delivers it. An adapter
   must report a disabled or unobservable step, not silently skip it.
3. Report `REPRODUCED` only for the same named violation at the same prefix.
   A different failure or earlier prefix is `DIVERGED`; an unavailable step,
   timeout or infrastructure failure is `INCONCLUSIVE`. A fully executed safe
   trace is `NOT_REPRODUCED` (`TESTED`), never `EXHAUSTIVE`. These are replay
   outcomes, not new engine verdicts. Retain the first differing index, not
   arbitrary application state. Cross-version replay is explicit: the old
   source trace remains fixed and each target build has its own result.

## Implementation boundaries

The schema in `internal/contract/contract.go` is shared. `contract.Load(path,
receipts, target, scope)` parses and checks files; `(*Input).ValidateSelectors`
checks resolved event or stage names. `contract.Evaluate` reduces a run into
a separate gate. The native probe owns `Plan.Projection`, test-only imports
and `RawEvidence.Projection`; move these results into `contract.projection`
before public output. The CLI owns flags, snapshots and output. The trace
inside `contract.trace` explicitly carries the complete alphabet, `events`
(including `[]`), a content digest and mode (`search` or `replay`). Keep the
top-level event list compatible with `verify.Report`. The application-facing
helper lives in package `replay`, separate from the embedded pure model
engine, so application adapters never enter the generated verifier module.

## Acceptance and delivery order

1. Freeze the contract schema, strict decoder, gate table and evidence
   identity vectors. Exercise stale source/domain/adapter, mixed receipts,
   unknown fields, no contract, an open dependency on a safe model, and a
   missing artifact. No unflagged JSON or exit-status drift.
2. After that shared boundary, independently implement native projection,
   dependency matching and Go replay. Integrate once through the CLI. Cover
   private fields, implicit and two-stage facts, inverted encodings, the
   lost-flag case, swapped wrapper arguments, early limits and deterministic
   witnesses. Keep the existing 1,152-input retirement comparison intact.
3. Use a repository-local delayed-write fixture with distinct send, revoke,
   fence and arrival events. Reproduce the original violation, reject a
   deliberately incomplete adapter before effects, then observe a safe replay
   on the corrected receiver and independently re-explore its model. Test the
   empty trace, a repeated state, an earlier violation and a lost reply.
4. Keep the v0.5.0 law and tuple regressions. Reuse the external 70-law trial
   as supplementary compatibility evidence only, not a required dependency
   of public CI. No implementation or performance measurements yet.

## Alternatives and non-goals

Embedding `assume` in the proof language could make a false law pass. A
separate verifier that copied projection expressions would miss wiring errors.
An external test launcher would broaden execution authority without defining
what a real event means. Reject all three. This proposal does not verify
arbitrary Go observers, prove external summaries, generate application
adapters, or lift finite exploration to unbounded participants, fairness,
progress, compositional proofs or general induction. Those require separate
contracts and counterexamples of their own.
