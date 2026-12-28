# ADR 0042: Group finite laws and reuse a retirement decision

Status: Accepted (design). Grouping works independently of
[native Go synthesis](0041-native-go-synthesis.md); the two-stage binding
uses that mode.

## Context

The ChangePreview trial needed eight eligibility laws and twelve lifecycle
laws. The same signature, result equation and signed preconditions recurred
throughout. The hard part is distinguishing a retired revision, a new revision
and a missing creation receipt, not writing the same guard twelve times.
A first-match decision table would be shorter, but changing row order could
then silently grant permission. Keep the [0037](0037-finite-law-synthesis.md)
contract: **all applicable laws must agree; each row must have one result**.

## Authoring surface

Allow one `rules` group for a [finite record](0040-finite-record-synthesis.md)
target. Its argument is the law binder, not a new runtime variable. In this
example `keep` is already resolved by a separate application policy.

```text
package lifecycle

type Facts = { keep: Bool, branch: Bool, retired: Bool, hasHead: Bool, sameHead: Bool, receipt: Bool, receiptKnown: Bool, preview: Bool, finalizer: Bool }
type Action = Idle | Ensure | Delete | Clear | Finalize | Retired | Rearm | RecordRetirement
synth func next(o Facts) Action

rules next(o Facts) {
  when !o.keep {
    withdraw: o.branch => Delete
    when !o.branch {
      clearStatus: o.preview => Clear
      when !o.preview {
        release: o.finalizer => Finalize
        forgetRetirement: o.retired => Finalize
        quiet: !o.finalizer && !o.retired => Idle
      }
    }
  }
  when o.keep {
    existing: o.branch => Ensure
    when !o.branch {
      when o.retired {
        absentHead: !o.hasHead => Retired
        identicalHead: o.hasHead && o.sameHead => Retired
        newActivity: o.hasHead && !o.sameHead => Rearm
      }
      when !o.retired {
        lostBranch: o.receipt && o.receiptKnown => RecordRetirement
        lostRevision: o.receipt && !o.receiptKnown => Retired
        fresh: !o.receipt => Ensure
      }
    }
  }
}
```

A `when` group conjoins its guard with each descendant's guard. For example,
`identicalHead` expands to this ordinary, universally quantified law:

```text
law identicalHead(o Facts)
  requires o.keep
  requires !o.branch
  requires o.retired
  requires o.hasHead && o.sameHead
{
  next(o) == Retired
}
```

* `rules` and `when` are contextual in synthesis input only. A block contains
  nested `when guard { ... }` groups or `name: guard => result` rows. Neither
  a wildcard, implicit default, `else` nor fallthrough is defined. Guards and
  results are exactly the 0040 fragment. Empty groups and duplicate law names
  are errors. A row is a law, not a sampled test or a new proof tactic.
* Lower to ordinary named laws before analysis. Keep binder identity, guard
  order, row span and enclosing spans. Permit additional ordinary laws and
  explicit checked proofs by name. Do not replace a failing supplied proof.
  Show the expanded law with its source row in diagnostics. The checked `.gt`
  artifact contains the expanded statements, not the shorthand.
* Charge each expanded law all assignments **before** filtering; bound nesting
  and expanded syntax before copying shared guards. Preserve the existing
  limits. A contradictory path is an invalid precondition, not dead code to
  optimize away. `CONFLICT` must cite both source rows and a named input;
  `UNDERSPECIFIED` must still exhibit two outcomes. Do not use an overlap
  warning as a substitute for either diagnostic.
* A lowering bug could change a guard before the existing statement check.
  Independently evaluate applicability directly from the grouped source over
  the same finite axes; compare the set of `(row identity, result)` pairs per
  input with the expanded laws, not only the winning result. Stream under the
  assignment budget. Losing one of two agreeing rows must fail. No checker
  rule or runtime instruction is added.

### Cost of this example

Counting a signed field occurrence as one guard atom, the original twelve
laws used 48 and the grouped source uses 24, including the guards on groups.
A document-level enumeration matched the named applicable rows and results
on all 512 inputs, including 16 with two agreeing laws. Removing
`identicalHead` leaves 16 gaps. Adding its opposite creates 16 conflicts.
Replacing it instead changes 16 unique answers without a conflict. This is
an equivalence check of the examples. The [compiler tests](../../internal/synth/rules_lifecycle_test.go)
also compare each applicable named law and result against the twelve
ungrouped laws, in both orders, and exercise the three mutations. Nesting
costs lines and indentation; it does not halve total source size or proof work.

## Two stages, one package-local function

The application determines whether to maintain a resource. The retirement
library determines what to do given that intent. Splitting them avoids an
unmanageable product, not just long names. Under the trial's independent
Boolean abstraction, eligibility uses seven facts and retirement nine. They
share `branch` and `preview`; `keep` is derived. Flattening yields thirteen
raw bits, or 8,192 rows. Twenty full-domain laws would cost 163,840 assignments
before guards, exceeding 65,536. Separate checks cost 8 × 128 + 12 × 512 =
7,168 assignments. Neither stage assumes that its caller ruled out a row.

Use an explicit, typed connection in native mode. The following is a wiring
excerpt; the two stages each retain their own types, one signature and laws.

```text
//go4t:stage eligible eligibility.gt
//go4t:from next.keep = eligible.keep
//go4t:fact eligible.branch = x.branchPresent
//go4t:fact next.branch = x.branchPresent
//go4t:fact next.retired = x.retiredHead != ""
//go4t:fact next.hasHead = x.head != ""
//go4t:fact next.sameHead = x.head == x.retiredHead
//go4t:yield Rearm = plan{action: previewRearm}
```

The entry file defines `next`; `eligible.keep` names the checked Bool result
of the local stage `eligible`. Resolve relative paths below the entry directory,
reject path escapes, nested stage declarations, cycles, duplicate aliases,
unbound inputs, implicit conversions and unused stages. The first composition
is one upstream decision feeding one downstream Boolean field, not a workflow
engine. Each input has one source: an exact direct field, an explicit fact or
one upstream result. No stage can read the other's locals, access I/O or
provide a proof lemma to its sibling. The entry owns the raw domain and all
`yield` mappings. Reuse identical typed projections without evaluating them
against different snapshots.

Check each stage independently, then compare the **composed** Go candidate
against the original raw Go function as in [0041](0041-native-go-synthesis.md).
Swapping a wire can preserve every stage proof and still break the program.
Include the stage chain and named fact values in a diagnostic for that input.
A stage's finite output is not independent evidence that its raw projection
was correct.

## What to reuse, and what not to reuse

The [retirement fixture](../../cmd/go4t/testdata/retirement/retirement.gt)
uses `next` above as a pure retirement policy. It is neither a new controller
recipe nor a standard library import. The compiler knows nothing about
retirement.

| Owner | Must supply |
| --- | --- |
| Application | Phase membership, policy presence, suspension/deletion, whether a failed application may keep an existing preview, and which event constitutes new activity. |
| Retirement policy | Withdraw in order: delete existing child, clear published preview, release bookkeeping. Maintain an existing child. Do not recreate a missing child for an unchanged or unknown retired head. A receipt with an unknown revision blocks recreation. |
| Go observer and executor | Establish exact ownership before reporting `branch`; distinguish read error from confirmed absence; derive revision equality without narrowing; persist receipts; fence writes by identity/version; re-observe after a mutation. |

`Delete` is a request, not evidence of disappearance. `Finalize` names a local
bookkeeping action, not permission to release an external obligation. Never
replace [the separate finalizer protocol](0039-controller-composition.md#cleanup-and-longer-workflows)
with this table. Neither `ApplyFailed` semantics nor a particular CRD, TTL,
credential, build system or queue belongs in a generic compiler.

Promote a versioned, pure policy only when a second independently owned
consumer can bind the same semantics and actions without new flags, precedence
rules or custom generator branches. Until then use ordinary local stages.
Require a negative fixture where the second consumer needs a different
retirement rule; it must keep its own policy rather than weaken the first.

## Acceptance and implementation order

1. Freeze a source-row representation with stable identities, explicit guard
   paths and spans. `parser` owns contextual parsing. `internal/synth` owns
   expansion, independent applicability checks and finite accounting. Ordinary
   input and emitted library syntax remain backwards compatible.
2. Compare all 512 rows, including abstract combinations the raw adapter may
   never construct, against the original twelve independent equations. Reverse
   the rows and require the same decisions. Cover simultaneous finalizer and
   retirement, absent head, equal head, new activity and both receipt cases.
   Removing `identicalHead` must expose a gap; adding a contrary `Rearm` row
   must expose a conflict. Changing that result alone is complete and must
   fail raw comparison, not be misreported as a contradiction.
3. The native coordinator owns stage resolution and wiring, reusing the same
   binding, lowering and comparison contracts. Re-run the original controller
   tests with the composed candidate. Measure total handwritten nonblank lines,
   repeated guard atoms, generated proof size, allocations and comparison
   coverage. Grouping may add lines; keep it optional and report that cost.
4. Keep the raw Go reference and an independently stated progress example.
   A fully consistent but mistaken specification is a valid synthesis result,
   not a validated replacement. No performance or reuse claim follows from
   this proposal alone.
