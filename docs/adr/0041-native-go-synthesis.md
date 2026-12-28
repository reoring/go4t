# ADR 0041: Synthesize a checked decision with its existing Go signature

Status: Accepted (design). Existing plain `synth`, `build --emit-go`,
`verify` and controller recipes keep their contracts.

## Problem and evidence

In the ChangePreview experiment (go4t `96b67d6`, Go 1.27.5, linux/amd64),
three Go decisions occupied 51 physical lines. Four synthesis inputs took 52
lines and the handwritten Go adapter another 47. All 27,677 representative
comparisons, 24 existing unit tests and three envtests agreed. Yet `extract`
rejected a private `plan` result containing a named action. A complete but
wrong specification that rearmed a retired revision passed law checking and
failed both the original tests and differential comparison.

Three different problems were hidden in those 47 lines:

* Copying a Boolean from a private Go field to a mirror is mechanical.
* Deciding which phases are terminal, or whether two revisions refer to the
  same activity, is domain knowledge. An optimizer must not invent it.
* Restoring a failure reason from the original input is a data dependency.
  A finite `Fail` decision alone does not preserve that payload.

Remove handwritten **Go glue**, not evidence about what fields mean. Generate
one reviewable package-local function, not an alternative controller. Existing
observation, identity checks, effects, ordering and retries remain in Go.

## Interface

Given a Go package with these existing declarations and a reference body for
`decide`, the caller keeps the same name, input and result types:

```go
type reason string
type observation struct { waiting bool; failure reason }
type plan struct { publish bool; reason reason }
```

The following `rules.gt` uses ordinary finite laws. `x` denotes the sole Go
argument, independent of its spelling. Direct same-name fields such as
`waiting` need no mapping. Each `yield` is a typed Go result expression, not
an instruction to perform an effect.

```text
package policy
//go4t:fact choose.failed = x.failure != ""
//go4t:yield Fail = plan{publish: false, reason: x.failure}
//go4t:yield Wait = plan{publish: false, reason: "waiting"}
//go4t:yield Publish = plan{publish: true, reason: ""}

type Facts = { failed: Bool, waiting: Bool }
type Action = Fail | Wait | Publish
synth func choose(o Facts) Action
law failed(o Facts) requires o.failed { choose(o) == Fail }
law waiting(o Facts) requires !o.failed && o.waiting { choose(o) == Wait }
law ready(o Facts) requires !o.failed && !o.waiting { choose(o) == Publish }
```

```sh
go4t synth rules.gt --against ./preview --func decide \
  --domain domain.json --emit-go ./_review
```

`--against` selects the Go package in the invoking module and `--func` selects
one package-level function. These options together request native output and
mandatory executable comparison, never a weaker fallback. `--emit-go` names a
fresh, separate review directory, not a source directory. Do not combine it
with ordinary `-o`. `--domain` is optional only for intrinsically complete
inputs. Use deterministic JSON on stdout and diagnostics on stderr. The
existing file-only mode still emits ordinary go4t on stdout or via `-o`.
Reject native directives without the native mode, and unknown, duplicate,
trailing or unconsumed `go4t:` directives in that mode. Old compilers may
ignore comments: pin the compiler and require the native report.

The example's domain file is `{"x.failure":["","offline","other"]}`. Both
Boolean values are implicit. Expect six executions. `"other"` is a literal,
not proof about every other string. The complete candidate signature is
`func decide(x observation) plan`. No public mirrors, new application module,
reflection, `unsafe`, generated `init`, or go4t runtime import in the file.

## Binding contract

1. **Resolve once.** Reuse the build selection and typed package in
   [`extract.Session`](../../extract/snapshot.go). Pin selected files, module
   context, replacements, Go toolchain, target architecture and build tags.
   For the example above, `choose.failed` names the finite field, not a
   Go field. The binding plan maps `choose.waiting` directly to `x.waiting`.
   Resolve private names in their own package by `go/types` identity. Import
   aliases in expressions are those of the selected function's file. Emit
   only required imports under collision-free aliases. Reject a changed
   snapshot before publication. No signature inference from generated text.
2. **Separate eligibility from translation.** A typed signature descriptor is
   not a successful `extract`. The [analysis](../../extract/analysis.go),
   [original-body isolation](../../extract/original.go) and [go4t lowering](../../extract/extract.go)
   answer different questions. A type rejected by the last need not block a
   typed Go comparison. Require the reference to pass purity checks, including
   reachable helpers, independently of whether it translates. Reject missing
   bodies, methods, generics, variadics, recursion, mutable globals and effects.
   Start with one value argument and one value result, scalar or flat named
   struct of supported leaves. No pointers, interfaces, embedded fields,
   maps, slices, locks, float, time or custom marshaling. External named scalar
   fields and constants keep their exact Go types. Reject inaccessible fields.
3. **Resolve facts explicitly.** A direct Boolean maps by exact Go identifier,
   never by case folding, position, JSON or a similar name. Other facts use
   `//go4t:fact stage.field = expr`. Parse a single Go expression, resolve
   selectors and constants and allow only `x`, direct fields, typed constants,
   literals, parentheses, `==`, `!=`, `!`, `&&`, `||` with ordinary Go typing.
   For scalar input use `x` itself. No calls, conversions, arithmetic, indexing,
   statements or template interpolation. Reject unknown fields, ambiguous
   mappings and accidental narrowing. List unused raw fields in the report;
   they still participate in raw comparison. A many-to-one fact projection
   is an explicit view, not a reversible representation ([0011](0011-lossless-boundary.md)).
4. **Resolve results totally.** Direct Bool results need no mapping when the
   type agrees. Otherwise require one `yield` per final constructor or Boolean
   value, including unreachable ones. Accept an assignable constant, exact
   input field copy or keyed literal of the exact result type with every field
   specified once. Require explicit zero values; new fields must force review.
   Resolve imported constants by package identity. Never infer an enum from
   `iota`, cast by ordinal, use a default result, or infer the output mapping
   from the reference body. Distinct outcomes with the same constant result
   require an explicit design change, not silent merging.
5. **Keep the finite core.** Use [0040](0040-finite-record-synthesis.md) for
   the fact record. Raw strings, named integers and payloads remain Go values;
   they need not be enumerated by the law checker. Initially the axes of the
   native profile are Boolean. Enum results are internal decisions mapped to
   Go expressions. [0042](0042-grouped-laws-and-lifecycle.md) defines the
   optional, acyclic composition needed for the two-stage preview decision.

## Checked tree and direct emission

`internal/synth` owns the finite layout and a deterministic decision tree:
`Split(axis, branches)` or `Leaf(result)`. Keep the existing axis order,
subtree elimination and resource limits. [Emit](../../internal/synth/emit.go)
continues to produce ordinary source and proof scripts. No native path may
publish before [statement preservation and checking](../../internal/synth/emit_check.go)
accept the exact emitted source. The tree is not proof evidence.

Add a restricted native lowering in `codegen`, not a second evaluator in the
CLI. Bind split axes to resolved Go expressions and leaves to typed returns.
Emit ordinary `if`/`switch` and local values; evaluate a reused fact once
when needed. Fuse stage edges as local scalar values rather than constructing
mirror records. Do not generate interface boxes, slices, maps, per-call
closures, reflection adapters or runtime dispatch tables on the hot path.
Type-check the actual formatted Go in its target package. Preserve the
ordinary exporter and its [ABI metadata](../../codegen/exports.go) for all
existing consumers.

**Optimization is not trusted.** For each stage compare its compiled native
finite core to the existing checked Go export on every finite fact row. Use
small package-local functions taking typed scalar axes so the harness calls
the same decision code as the final wrapper, not a regenerated lookalike.
Keep private stage functions and their callers in the same candidate file.
Compare enum identities by the checked constructor mapping, not ordinal
coincidence. Reject a missing constructor, dropped branch, differing result,
partial traversal or exhausted budget. This comparison does not exercise the
raw input projection or output payload mapping; the next gate does.

## Independent comparison and publication

Run only on trusted packages. Go initialization and tests can execute code;
the isolated build workspace is not a sandbox. No implicit network fetch,
source edits, production credentials or deployment. Keep application code
and captures out of compiler fixtures. Public regression tests use small
self-contained Go packages.

1. **Raw domain.** Derive the domain from the original signature before
   applying any fact mapping. Booleans use both values. Named string and
   integer types are open, even with a list of constants. Require nonempty,
   per-field, losslessly typed lists for open axes; reject unknown keys,
   duplicates, overflow, empty sets and wrong JSON types. Parse integers
   exactly. Enumerate the full Cartesian product lazily, with checked counts
   and independent raw and per-stage limits. Include any referenced comparable
   input literal and at least one other value for an open classification. For
   field-to-field equality, demand equal and unequal witnesses whenever
   feasible; include two distinct nonempty revisions and a missing revision.
   Mark projection rows without concrete witnesses separately. Never report
   a representative-domain result as an all-Go-input proof.
2. **Compile the real pair.** Extend [executable staging](../../internal/verification/stage.go)
   and [same-package bridging](../../internal/gobridge/source.go), not the
   synthesis interpreter. Use a private copy or Go overlay in the original
   build context. Keep the original body intact except for a fresh reference
   name, and install the exact candidate file under the original name. Reject
   recursion, collisions, build-selection differences and unsupported package
   initialization. Preserve source-file import scopes and declarations when
   separating the original. A typed test harness constructs original Go values
   by field name, including private fields. Pass the **same raw value** to
   both functions without passing the reference through candidate projections.
   Compare the entire comparable result, including reason payloads, pin flags
   and zero values, before serializing a diagnostic. Neither `extract` output
   nor an inverse of `yield` is the oracle.
3. **Evidence.** Reuse [verification verdicts](../../verify/verify.go) and
   [driver isolation](0036-verification-boundaries.md). Report synthesis,
   per-stage translation and raw comparison separately, with checked/expected
   counts, declared domain, build identity and artifact digests. First mismatch
   gives a replayable input, both outputs and implicated bindings. An incomplete
   execution yields `BOUNDED` or `UNKNOWN`; an unsupported signature yields
   `UNSUPPORTED`. No sampling, skipped tests or solver fallback. A successful
   process with no valid report is not evidence. The first release uses finite
   execution, not SMT over strings or arbitrary Go structs.
4. **Acceptance.** Exit zero only if all stages are `SYNTHESIZED`, each native
   core comparison is `EXHAUSTIVE`, and the raw pair agrees on the entire
   declared domain (`EXHAUSTIVE`). A law proof may succeed while equivalence
   fails. Retain that distinction. A known bug in the old Go is not a reason
   to weaken the comparator; an intentional behavior change is a different
   review outside this migration mode.
5. **Publication.** Stage under the destination parent. On success atomically
   publish a fresh directory containing the checked `.gt` stages, native Go,
   evidence and digests. Never overwrite an existing destination, write into
   the target package or silently use stale artifacts. For an adoption trial
   run the original callers' unchanged tests against the same candidate bytes
   via overlay. Production cutover is a separate reviewed replacement, not
   another function kept alongside the original. Keep a pinned pre-cutover
   reference for subsequent comparisons; never compare generated code to itself.

## Performance and adoption gates

The original `decidePreview` measured 4.739 ns/op, 0 B/op, 0 allocs/op;
the hand-adapted generated version measured 34.13 ns/op, 16 B/op, 1 alloc/op
(medians of three 200,000-call runs over eight action paths). This does **not**
identify the allocating expression or measure reconcile latency.

* Before optimizing, isolate projection, finite decision and result conversion
  with allocation measurements and Go escape diagnostics. Use the same input
  mix, toolchain, architecture, sink and invocation shape for the original,
  old adapter and native candidate. Measure short, reproducible runs after
  warm-up. Record per-path `AllocsPerRun`, `-benchmem`, generated size and
  check cost. Require **zero allocations on every supported path**, including
  the string payload copy, on the supported reference toolchains. Report
  timings separately; no machine-specific nanosecond guarantee. Keep a failed
  performance target distinct from a failed proof.
* Reproduce the private trial without a handwritten Go bridge: 27,648 preview
  inputs (12 phase representatives × 128 flags × 3 heads × 3 retired heads ×
  2 receipt heads), 24 build inputs and 5 source inputs. Require the same
  eight lifecycle actions, all 24 unit tests and three envtests, and equal
  reads, ordered writes and requeues in the five fixture scenarios. Include
  missing, contradictory, same-revision rearm, swapped fields, wrong enum
  mapping and lost failure payload mutations. The last four must fail even
  when the abstract laws are satisfiable.
* Count handwritten laws, mappings and domain declarations separately from
  generated output. Zero handwritten Go glue is not a line-count saving if
  the same complexity moves into bindings. Prefer the existing Go with
  [sidecar checks](0034-direct-go.md) if maintenance or runtime cost loses.

## Measured consequences

The same ChangePreview source and domains were exercised again on Go 1.27.5,
linux/amd64. Both bodies passed the 24 existing unit tests and three existing
envtests. The five measured reconcile scenarios had identical client read
counts, ordered write targets and requeues. These were overlays, not an
application migration. The comparison covers declared inputs, not arbitrary
strings or all event interleavings.

| Decision | Raw Go inputs | Finite core rows checked | Rows reached by the raw inputs |
| --- | ---: | ---: | ---: |
| Preview eligibility → lifecycle | 27,648 | 128 → 512 | 96 → 320 |
| Build | 24 | 16 | 16 |
| Source | 5 | 4 | 3 |

All four deliberately faulty candidates (same-head rearm, swapped projections,
swapped action constants, dropped failure reason) passed synthesis but failed
raw comparison. No review directory was published for those runs.

Native `decidePreview` took 10.60 ns/op versus 8.77 ns/op for the original in
the same measurement (median of three 200,000-call runs; eight paths). The
old adapter in a separate run took 49.29 ns/op versus its 8.159 ns/op control.
Of the individually measured old projection, eligibility, lifecycle and
result mapping, only the lifecycle call allocated (16 B/op, one allocation).
`AllocsPerRun` reported zero for each of eight native preview actions, five
build paths and three source paths. These are not whole-controller timings.

The three generated replacements totalled 5,024 bytes. The four checked
stages totalled 11,518 bytes including declarations, directives and proofs.
Generation, comparison and rechecking took approximately 10–11 seconds per
target on this build host. Handwritten Go adapters fell from 47 lines to
zero, but the four new inputs used 92 nonblank lines (59 policy/type/layout
lines and 33 binding directives), plus three one-line JSON domains. The
old laws and adapter had 86 nonblank lines combined; the original Go
functions had 51. This result supports eliminating the runtime boundary,
not a claim of fewer handwritten lines.

## Ownership and implementation order

The shared types live in `internal/native/contract.go`. The first native
profile takes a nonempty flat Bool **record** per stage, with Bool or
nullary enum results. `x` may itself be a raw scalar. The tree handed to
lowering is the checked, reparsed go4t decision expression; no duplicate
decision IR. Compiled cores take one bool per axis, in declaration order,
and return bool or the exact constructor spelling as a Go string. The latter
is an internal label, never a user-facing Go enum conversion.

* `extract.Session.NativeReference(path, name string) (*native.Reference, error)`
  owns typed eligibility, selection digest and build identity.
  `extract.RecheckNative(ref *native.Reference) error` detects drift.
* `internal/nativebind.Bind(p *native.Plan) error` resolves expressions,
  direct fields, constants, types, imports and input equality constraints in
  place once; consumers treat the resulting plan as immutable.
* `internal/nativebind.Domain(p *native.Plan, data []byte, limit uint64)
  (native.Domain, error)` validates exact raw values. Nil data means no file.
  Return `ErrLimit` (wrappable) when a complete product exceeds the limit.
* `codegen.GenerateNative(p *native.Plan) (native.Candidate, error)` emits
  the complete replacement, including the private core functions, in one file.
* `internal/verification.CompareCore(ctx context.Context, stage native.Stage,
  candidate native.Candidate, index int) (verify.Report, error)` owns the
  compiled per-stage comparison.
* `internal/verification.CompareRaw(ctx context.Context, p *native.Plan,
  domain native.Domain, candidate native.Candidate) (native.RawEvidence, error)`
  owns package-local execution, including private result fields.
* `parser` and `internal/synth` own grouped laws as in 0042. The integration
  owner assembles stages, calls both gates, publishes evidence, exercises
  the CLI, and repeats the original package trial. No new external dependency.

`internal/nativesynth` assembles the plan and validates the evidence.
`cmd/go4t` owns the review directory and final snapshot check. No runtime ABI
or proof rule changes. No automatic controller migration or release.
