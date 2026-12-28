# ADR 0043: Derive the inputs and split of a finite decision

Status: Accepted (opt-in). Not available in v0.3.0.
[0044](0044-independent-obligations.md) covers proofs, independent requirements
and the joint acceptance tests. Neither proposal authorizes a product change.

## Context

A policy author should be able to describe **one observation and one decision**.
The compiler can choose which facts each part reads. The author must still say
what those facts mean. For example, no field name tells us whether a read
failure means revocation or whether the last known connection may survive it.

Two trials motivate this distinction:

* The reported Neon Continuity experiment hit a 10,000-step limit on an
  11-Bool decision. A hand split used five hazard flags for `veto` and six
  other flags plus that Bool for `selectAction`. It still needed 32 lines
  of input conversion. The report does not identify the exact exhausted
  checker operation. Capture that diagnostic before attributing it to tree size.
* [ChangePreview](0041-native-go-synthesis.md#measured-consequences) eliminated
  the handwritten Go adapter but used 33 **directives**, including output
  mappings. These are not 33 redundant field copies. It also shares facts
  between [explicit stages](0042-grouped-laws-and-lifecycle.md#two-stages-one-package-local-function).

At [v0.3.0](https://github.com/reoring/go4t/tree/09053a1284193d0fd34e6dd09c766af49d7c146f),
[`Analyze`](../../internal/synth/analyze.go#L17) already resolves a record,
[charges every equation](../../internal/synth/analyze_laws.go#L65) before
filtering guards and [solves the full table](../../internal/synth/analyze_rows.go#L25).
[`decision`](../../internal/synth/emit.go#L108) already skips an axis when its
suffixes are equal. [Native binding](../../internal/nativebind/bind.go#L14)
already supports direct same-name Boolean fields. What is missing is an
internal Boolean decision shared across a set of fields without requiring
the caller to invent two record types, their projection and their wiring.

## Decision: keep one public function

Use `go4t synth policy.gt --plan auto -o generated/policy.gt`. The same
option composes with `--against DIR --func NAME --domain FILE --emit-go NEW_DIR`.
It does not select native mode by itself. Leave the default v0.3.0 path intact;
`controller` does not acquire this flag. The initial opt-in profile is a
single flat, nonempty **Bool** record, with Bool or a local nullary enum as
result. Existing scalar and mixed-enum input modes remain available without
it. Reject unsupported opt-ins explicitly. Do not combine automatic planning
with authored `stage`/`from` in this version: the explicit connection already
owns the partition and its evidence. `fact` and `yield` remain available.

Example policy, deliberately smaller than Neon. This is one complete input,
not an inferred statement of the product's continuity rules:

```text
package access

type Seen = { revoked: Bool, fault: Bool, replaced: Bool, ready: Bool, connected: Bool, retry: Bool, logged: Bool }
type Action = Withdraw | Publish | Preserve | Wait
synth func decide(o Seen) Action

rules decide(o Seen) {
  revoked: o.revoked => Withdraw
  broken: o.fault => Withdraw
  replaced: o.replaced => Withdraw
  when !o.revoked && !o.fault && !o.replaced {
    publish: o.ready => Publish
    preserve: !o.ready && o.connected => Preserve
    wait: !o.ready && !o.connected && o.retry => Wait
    alsoWait: !o.ready && !o.connected && !o.retry => Wait
  }
}
```

`logged` never appears. `retry` distinguishes **which law** applies but not
**which action** to take. Both remain in `Seen`; neither is needed to execute
`decide`. The three withdrawal rows overlap and are not overwritten. The
negative hazard guards above are essential: a simultaneous withdrawal and
publication must be diagnosed, not resolved by the optimizer's branch order.

### Ownership and invariants

| Value | Owner and lifetime | Must not change |
| --- | --- | --- |
| Observation layout | `internal/synth` resolves once per target. Each axis has a declaration identity, field name, type, domain and original stride. | Full input order, public record and Go ABI, even for unused fields. |
| Source requirements | Analysis keeps each original law/row identity, span, enclosing guards, result and binder. | The complete applicable set per original input, including agreeing rows; never infer it from a minimized decision. |
| Solved table `F` | `Analyze` alone constructs the immutable [Table](../../internal/synth/contract.go#L10). | One result per full input. Neither the planner nor an invariant can set a missing result. |
| Decision plan | `internal/synth` derives one ephemeral plan per table. The flat plan is always the semantic reference. | Every internal argument refers to one original axis or the one derived bit. No string-based rebinding or second observation. |
| Published candidate | `Emit` owns checked go4t bytes; native codegen consumes the reparsed target. CLI alone publishes. | No plan, cache or successful intermediate stage is itself a proof or a deployable product. |

Keep the analysis, grouped [source applicability check](../../internal/synth/rules_check.go#L10),
conflict-before-gap diagnostics and preflight accounting of [0037](0037-finite-law-synthesis.md).
**Plan after solving, before proof construction.** This ordering can reduce
proof work; it cannot make an over-budget source table legal. In particular
20 laws over 13 flags still require 163,840 assignments and stop at 65,536.
Keep ChangePreview's explicit 7,168-assignment plan, not a special exception.
Replacing full enumeration with symbolic coverage would need another decision.

### Automatic projection

1. Resolve every direct field occurrence in guards (including inherited ones)
   and results. Record its source uses. A whole-record target call is not a
   read of every field. Reject ill-typed and unknown fields before pruning.
2. For each original axis `i`, compare all paired results that differ only in
   `i`. Retain `i` iff some pair differs. This is the **semantic support** of
   `F`, not the union of textual references. Pick the first differing pair as
   a diagnostic witness. A dropped axis is independent in every context;
   changing dropped axes one at a time proves their joint irrelevance.
3. Build an internal view with ordered original indices. For a projected tuple
   read the representative full row with dropped bits false. Verify the lifted
   result on **every** full row. Empty support yields a constant without an
   empty public record. Preserve every original guard in proofs. A field used
   only by an independent obligation remains in that obligation's domain.
4. Derive projections only **within** the decision. Never guess a raw Go fact
   from a similar name, a zero value, an enum ordinal or the reference body.
   Preserve typed `fact` expressions, payload copies, all `yield` cases and
   raw input axes, including unused ones. A raw field used only to construct
   the return value must still be read. Check every declared binding even if
   optimization makes it unnecessary for the result. No new observer or API
   call is generated.

## One exact Boolean cut

Represent a candidate as `Flat(tree)` or `Cut(A, B, g, h)` where `A` and `B`
are disjoint ordered subsets partitioning the semantic support. The cut must
satisfy `F(a,b) = h(g(a),b)` for every pair. All three trees use the existing
ordered, equal-suffix-eliding decision builder. No solver or heuristic is
allowed to decide **validity**.

For a candidate `A`, fix its bits to each value `a` and read the vector
`V_a = [F(a,b) for b in B-order]`. Distinct vectors are distinct behaviours
that the second stage must distinguish. With three vectors a single bit
cannot suffice: discard the cut. With one, `A` was redundant. With two,
assign false to the vector of the all-false `a`, true to the other. Define
`g(a)` by vector identity and `h(bit,b)` by indexing the corresponding vector.
Compare vectors exactly, never by hash alone. Both values of the derived bit
have a witness. Its name and polarity convey **no business meaning**.

For the example, the three hazards give two vectors: a normal policy and
constant `Withdraw`. The resulting tables have 8 and 8 entries, versus 32
rows over supported fields and 128 original observations. A five-hazard cut
on the reported eleven-bit example would give `32 + 2 × 64 = 160` entries.
These are table sizes, **not** counts of checked original inputs, proof steps,
laws, or a speedup. A reduced flat tree may already be cheaper.

### Deterministic search and cost

* Always construct the supported flat baseline under the ordinary node limit.
  For each distinct constant outcome propose the union of guard axes of all
  rows requiring it. Also propose the support of each distinct guard path
  (including shared `when` prefixes) and every declaration-order prefix of
  the supported axes. Intersect with support, remove duplicates, and consider
  both orientations. Skip empty sides and cuts with no table-size saving.
  This finds the illustrative veto without recognizing any field name.
* Use masks in original declaration order. For at most 14 axes a bitset of
  at most 16,384 masks suffices. Order proposals by increasing
  `2^|A| + 2^(1+|B|)`, then numeric mask, never source law order or map
  iteration. Try at most 64 distinct masks, at most 1,048,576 vector entries
  total. Stream one vector at a time, retaining at most two representatives;
  stop at a third. Preflight shifts and products. Search is incomplete by
  design. Exhausting this **optional search** discards untried plans, never
  skips a required check or implies that no factorization exists.
* Rank exact cuts by total serialized decision nodes (including the wire),
  maximum path tests, table size, then mask. Keep only the best cut and the
  flat baseline. Try the smaller estimated combined body and defining-proof
  node count first, preferring flat on ties. Count printed occurrences, not
  shared pointers. A candidate over the emission estimate limit is ineligible,
  not permission to enlarge it. For a generated **defining** proof fuel
  failure only, try the other exact shape once under the same per-proof limits.
  Report attempts. Never select by an independent obligation, override an
  explicit proof, or retry a changed statement, internal mismatch or timeout.
* No advantageous cut is a normal flat result. Failure of all eligible plans
  is `UNKNOWN` with phase, counters and original location. Preserve the
  [16,384 rows, 65,536 assignments, 131,072 generated nodes](../../internal/synth/contract.go#L28)
  and [proof budgets](0033-proof-branch-fuel.md). Charge all generated body,
  expanded rule and proof nodes together per candidate. Use bounded scratch
  space, not a full truth table per proposal. No fallback to sampling.

## Lowering and independent checks

1. Validate disjointness, index order, widths, result types and totality.
   Independently traverse the selected plan on each **original** row and
   compare with `Table.Results` in full stride order. Recompute the input
   to each subtree directly from original indices; do not reuse the cofactor
   builder's packing routine. A mismatch is an internal error with that row.
2. Emit a single ordinary function. Use an exhaustive Bool `match` on the
   upstream decision expression followed by the two residual trees, each
   reading original record fields. No generated helper declarations, new
   exported types, projected records or synthesized stage files are needed.
   Count each printed arm. Allow only this restricted closed selector shape
   in addition to today's direct field splits. Validate the parsed body's
   selector and branches on all original rows against `F` before discarding
   the table. This check does not replace proof checking.
3. [0044](0044-independent-obligations.md) proves defining laws on that
   public function and then checks independent obligations. The original
   declaration list and signature stay checkable by [statement preservation](../../internal/synth/emit_check.go#L17).
   Changing the order of rules may reorder statements but not the selected
   cut or the function's result. Explicit proof scripts remain binding.
4. In native mode the derived bit is **inside** the single existing stage.
   Extend [native lowering](../../codegen/native.go#L134) to emit it once as
   local control flow in the same scalar core. No free helper for the driver
   to substitute. [CompareCore](../../internal/verification/native_core.go#L23)
   still compares that actual core with the checked export over **all original
   axes**, not just reachable or projected inputs. [CompareRaw](../../internal/nativesynth/run.go#L131)
   still compares the entire Go return value with the original body on the
   original declared domain. Keep snapshot checks and publication unchanged.

For `--plan auto`, put a concise plan summary on stderr for plain synthesis;
stdout remains source. For native synthesis include an additive `plan` in the
stage report: original axes and row count, unused-in-result fields, selected
shape, cut axes, bit polarity convention, local table sizes, attempted masks,
search truncation, emitted node count and full validation count. Do not invent
another `StageReport` or conflate `uncovered` raw reachability with pruned axes.
On a flat result say why; a diagnostic must distinguish analysis, planning,
proof, binding and executable comparison. Existing commands keep their format.

## Alternatives and delivery boundary

* **Only scan field names.** Cheap, but misses `retry`, does not find a cut
  and can hide dependencies in a result projection. Use syntax for provenance,
  full tables for independence.
* **Always introduce a veto stage, or infer priority from row order.** This
  changes policies with conflicting rows. A two-vector cut is a property of
  the solved function, not an interpretation of words like `revoked`.
* **General BDDs, multi-bit cuts or unrestricted DAG mining.** Potentially
  useful beyond the row bound. Not needed to validate one Boolean cut; variable
  ordering, repeated printing and new resource limits need separate evidence.
* **Raise proof fuel or project before coverage.** Neither proves the original
  specification. Do not change the checker or assignment accounting here.

The opt-in first targets ordinary `synth`, then the same plan in native mode.
Keep manual stages for shared inputs and large products. Acceptance requires
[the joint gates](0044-independent-obligations.md#acceptance-and-measurements),
not just finding a smaller table.

## Measured consequences

The [public fixture](../../cmd/go4t/testdata/access/policy.gt) puts `ready`
and `connected` before the hazards to expose repeated tests. Nine masks
were evaluated. The selected cut used `revoked`, `fault`, `replaced` and
two tables of eight entries. Neither `logged` nor `retry` was needed by the
decision. [CLI tests](../../cmd/go4t/planning_test.go) checked the entire
128-row product at the planner, native core and original Go boundaries.

The original eleven-bit Continuity input puts the hazards **first**. Of
36 masks considered, an exact cut was available, but the flat body and its
defining scripts cost no more. The planner kept the flat body. The benefit
there came from splitting only unresolved projections in the proof, not
from forcing a second stage. [0044](0044-independent-obligations.md#measured-consequences)
records the remaining work at the application boundary.
