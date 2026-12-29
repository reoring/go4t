# ADR 0047: Prove transition safety by induction

Status: Implemented in the v0.7.0 development tree, not part of v0.6.0.
[Implementation roadmap (日本語)](../roadmap-v0.7.0.ja.md).

## Problem

A user should be able to state `safe(s)` once and ask whether it holds after
any finite sequence of modeled events. Today the [lifecycle model](../../examples/verified-lifecycle/lifecycle.gt)
proves `initialIsSafe` and `preservesSafety` with a handwritten case split
covering 15 events. The [controller model](../../controller/example/model/properties.gt)
proves preservation for a projection, not the whole state. Neither example
needs a new rule of logic. The missing work is constructing the obligations,
finding a sufficient invariant and explaining failures.

[Exhaustive exploration](0029-exploration.md) already covers arbitrarily long
runs **of the closed graph it explored**. Induction is a different route to
safety: it need not discover that graph. It can also be harder: preservation
quantifies over states the model can never reach. The existing `induction xs`
[tactic](../laws.md#structural-induction) descends through constructors of a
value; it is not induction over an execution history.

## User interface

```sh
go4t prove ./model --invariant safe
go4t prove ./model --invariant safe --candidate pendingIsFenced
go4t prove ./model --invariant safe --strengthen auto --emit-proof ./review
```

Use the `explore` entry points: `initial() State`, `step(s State, e Event)
State`, and a named predicate `safe(s State) Bool`. Default to `safe` and no
strengthening. `--candidate NAME` is repeatable; each name must resolve to a
distinct, pure, total `State -> Bool` function in the entry package. It is a
**candidate**, not an assumption. `--strengthen auto` adds a bounded template
pool. `--emit-proof` names a fresh directory. No `transition` keyword, new
meaning of `invariant`, runtime library, or changed `explore` semantics.

The first release profile is one self-contained `.gt` package, one or more
files, the embedded prelude, a nonempty flat `State` record of Bool fields,
and a nonempty `Event` enum with nullary constructors. Resolve types and
constructors by identity, not text. Reject user imports, external effects,
recursion, generics and unsupported proof dependencies in the selected
closure; do not approximate them. The broader existing lifecycle example is
a **reference**, not a promised first-profile input. An explicit out-of-profile
request returns `UNSUPPORTED`, never an implicit fallback to exploration.

## A safety property that is not inductive

A sender may queue a write. `Fence` closes the receiver, hides the value and
invalidates any outstanding write. Delivery can still occur. `Reopen` waits
for the slot to drain. Only the receiver decides whether delivery changes
visibility. This is a deliberately small pure model, not a claim about an API.

```go4t
package delivery

type State = {closed: Bool, pending: Bool, invalidated: Bool, visible: Bool}
type Event = Send | Fence | Arrive | Reopen deriving Debug

func initial() State { State(false, false, false, false) }

func step(s State, e Event) State {
  match e {
    Send => if s.closed { s } else { s{pending: true, invalidated: false} }
    Fence => s{closed: true, invalidated: s.pending, visible: false}
    Arrive => if s.pending {
      s{pending: false, invalidated: false, visible: !s.invalidated}
    } else { s }
    Reopen => if s.pending { s } else { s{closed: false} }
  }
}

func safe(s State) Bool { !s.closed || !s.visible }
func pendingIsFenced(s State) Bool { !s.closed || !s.pending || s.invalidated }
```

`(closed, pending, invalidated, visible) = (true, true, false, false)` is
safe, but `Arrive` makes it unsafe. This refutes induction with `safe` alone.
It is **not** an execution from `initial()`: `Fence` invalidates the pending
write. Adding `pendingIsFenced` excludes the spurious predecessor. It also
creates a proof obligation. Changing `Fence` to set `invalidated: false`
violates that obligation and makes `Send, Fence, Arrive` a reachable failure.
`Send, Arrive` must still make a value visible in the good model. A system
that never publishes is not an adequate positive example.

## Proof contract

Let `P` be the requested predicate and `C` the surviving auxiliary predicates.
Freeze `I(s) = P(s) ∧ ⋀{c(s) | c ∈ C}`. For the empty pool `I = P`. The user
cannot remove `P`, change `initial` or restrict the event alphabet.

| Obligation | Statement | Why it is needed |
| --- | --- | --- |
| Base | `I(initial())` | The strengthened region is inhabited by the actual initial state. |
| Preservation | `∀s,e. I(s) ⇒ I(step(s,e))` | Every event preserves the entire region, including all helpers. |
| Consequence | `∀s. I(s) ⇒ P(s)` | The proved region guarantees the requested safety property. |

These imply `P` by induction on the length of any finite event list. The
consequence follows by construction, but emit and check it explicitly so a
wrong target cannot silently change the theorem. No progress, fairness,
parameterized participant count, external observation or Go conformance claim
follows. A fixed finite model is still a fixed finite model.

For the example the proposed generator emits the equivalent of these
ordinary declarations. Names shown are illustrative; allocate fresh private
names after resolution. `match e` must enumerate constructors explicitly,
without a catch-all. Adding a constructor must invalidate the old artifact.

```text
func _region(s State) Bool { safe(s) && pendingIsFenced(s) }
law _base() { _region(initial()) } proof { refl }
law _step(s State, e Event) requires _region(s) {
  _region(step(s, e))
} proof {
  match s {
    State(c, p, i, v) => match c {
      true => match v {
        true => absurd
        false => match p {
          true | false => match e { Send | Fence | Arrive | Reopen => refl }
        }
      }
      false => match p {
        true | false => match e { Send | Fence | Arrive | Reopen => refl }
      }
    }
  }
}
law _goal(s State) requires _region(s) { safe(s) } proof { auto }
```

**Checked baseline, not generator output.** Appending this handwritten
certificate to the model passes `go4t check` at v0.6.0 (`26968b8158`).
Splitting on `e` alone and calling `auto` in each arm got stuck on `Send`.
After the constructor and field splits above, the checker already determines
`i` when closed, pending and not visible; splitting it again is an error.
Consequently try `refl` first, split unresolved discriminators only, close
contradictory branches with `absurd` and use bounded `auto` where useful.
One quantified preservation law owns event coverage; per-event rows
are diagnostics, not independent alternatives to this law. Do not split the
law to reset fuel. Respect [ADR 0033](0033-proof-branch-fuel.md). No new SMT
dependency or trusted reduction. A search hint, table, missing counterexample
or receipt can never discharge an obligation.

## Second acceptance case: same data, different authority

The minimal example drains its single slot before reopening. That alone
does **not** check a protocol where a fenced request can remain in transit
across reauthorization. Add a separate, two-grant fixture. It is a design
regression case, not an observed incident or an unbounded-generation proof.

* Pin one resource and grants `G`, `G2`. Track a delayed request's original
  grant separately from the current one. Closing `G` stops new sends.
  `Open(G2)` requires completion for `G`: every required destination is
  accounted for and old effects are fenced. Merely replacing the current
  record cannot discharge an older obligation. No third grant or ID reuse.
* Separate send, receiver acceptance, reply delivery and status publication.
  Never infer acceptance from a reply. An old reply may describe a real,
  earlier acceptance; it must not authorize publication for `G2`. Restart
  cannot erase a sent request. Keep the original operation identity through
  the last observable effect.
* Freeze payload **and usage** across the grants in the positive case. Reuse
  the very same data reference. After closure, a **new use** under `G` must
  be denied and an otherwise eligible use under `G2` must succeed. These are
  two decision obligations plus a reachable positive scenario, not an
  assertion that `G != G2` implies different data hashes. Vary usage alone
  in a separate case: equality of bytes is not use compatibility.
* Distinguish an explicitly unused destination from missing evidence.
  Check equality of the required and recorded key sets in both directions
  on a small fixed universe, including a missing key and an extra key.
  Do not assert a convenient `complete=true` at the model boundary.
  The source of the required set must be independent of the recorded set.

In the Bool profile represent each bounded distinction explicitly. Derive
completion and acceptance from events and observations; do not encode the
desired invariant as a `requires` restriction on the transition law.
Use the [projection and evidence contract](0046-verification-contracts.md)
to check supported raw distinctions separately from the model. A trace
showing work **can** resume is a reachability witness. Proving that work
**will** resume needs scheduling and fairness assumptions outside this ADR.

## Strengthening: selection before invention

Start with `P` alone. If proved, do not enumerate candidate states. Otherwise
use a Houdini-style elimination loop over the explicit candidates, plus the
following optional templates for distinct Bool fields `a`, `b`, `c`:
`a ⇒ b` and `(a ∧ b) ⇒ c`. Enumerate by declaration order, with `a < b` for
the symmetric antecedent. Normalize duplicate templates and record origin.
This finds the example's `closed ∧ pending ⇒ invalidated` without being told
its name. It is not arbitrary invariant synthesis.

1. Check the original model independently. Evaluate `P(initial())` and
   candidate predicates on that same value. Remove candidates false there;
   never discard the safety predicate. A false `P(initial())` needs an
   executable initial-state witness, not a candidate change.
2. Freeze one candidate set for the round. Find a concrete predecessor
   satisfying **all** of `I`, an event, and failed postconditions. Remove
   only auxiliary predicates refuted by confirmed transitions. A stuck proof
   is not evidence against a candidate. Restart with the weaker conjunction;
   a previously excluded predecessor may now matter. Never assert a sibling's
   postcondition as a premise. Mutually supporting predicates are allowed
   because they share a proved base and simultaneous preservation step.
3. If `P` fails from this region, deleting conjuncts cannot exclude that
   predecessor. Stop weakening and diagnose reachability. If no predicate is
   eliminated, stop. For `k` candidates there are at most `k+1` elimination
   rounds per pool. A fixed point alone is not proof.
4. Rebuild and check the three obligations on the final region from scratch.
   Keep stable declaration order for emitted predicates and explanations.
   Do not claim minimality or uniqueness of the retained set.

Use the existing executable finite-domain machinery for concrete diagnostics,
not a second expression interpreter. Iterate rows in declaration order
(`false` first, last field fastest), events in constructor order. Compile once
per frozen model for selection; keep the modeled `step` independent of the
candidate filter. Never materialize a Cartesian array of traces. Proposed
initial caps: 256 auxiliary candidates, 1,000,000 evaluated state/event pairs
across all rounds and 30 seconds of search, excluding compilation. Check sizes
without overflow, charge retries to the same run, and report truncation. Do
not silently drop excess candidates. These are search limits, not limits on
execution length. A checked proof does not require exhausting the search.

## Diagnostics, evidence and trust

Use the [existing verdicts](../../verify/verify.go) and a separate induction
report. Print JSON on stdout, human diagnostics on stderr. Only `PROVED`
exits zero for `prove`. Invalid files or options are input errors, not a
verification result. Report the target, subject digest, ordered alphabet,
selected/dropped candidates with reasons, round and work counts, each
obligation's state and applicable witness. Use `NOT_RUN` for a skipped
obligation; it is not a top-level verdict. Do not misuse `checked` for a
number of unbounded executions.

| Evidence | `prove` verdict | Detail |
| --- | --- | --- |
| Three checked obligations on the frozen model | `PROVED` | `execution_length: unbounded`; report the actual model scope |
| Replayed initial or reachable violation of `P` | `COUNTEREXAMPLE` | Link the original `explore` report, including the empty initial trace |
| Concrete preservation failure, no reachable failure established | `UNKNOWN` | `reason: NOT_INDUCTIVE`; record `before`, `event`, `after`, failed predicate and reachability separately |
| Diagnostic search cut or proof fuel exhausted | `BOUNDED` | Identify the cap and incomplete phase |
| Checker stuck, unsupported model, or replay disagreement | `UNKNOWN` / `UNSUPPORTED` | Never conflate a failed proof with an unsafe system |

For a concrete preservation failure, reuse `explore.Search` from the real
initial state against **P**, not `I`. Replay any reported shortest trace and
require the same first failing prefix. Do not construct an event list from a
one-step induction witness. If exploration closes safely, report its separate
`EXHAUSTIVE` result and keep `prove` inconclusive. This rules out a reachable
safety violation; it does not prove every failed *helper* is unreachable.
If the frontier is cut, leave reachability unknown and return `BOUNDED`.
A replayed safety violation takes priority over an inconclusive proof.
Contradictory proof and execution evidence is an internal error (`UNKNOWN`),
never a successful publication. Never manufacture a
v0.6.0 attributed trace: use an independent contracted `explore` run for
[application replay](0046-verification-contracts.md). `prove` neither accepts
receipts nor changes the adoption gate in this proposal.

For example, a direct proof attempt on the unmodified example can produce
this diagnostic fragment. The witness is intentionally **not** encoded as
`verify.Report.events` or `contract.trace`:

```json
{
  "verdict": "UNKNOWN",
  "reason": "NOT_INDUCTIVE",
  "target": "safe",
  "induction": {
    "failed": "safe",
    "before": {"closed": true, "pending": true, "invalidated": false, "visible": false},
    "event": "Arrive",
    "after": {"closed": true, "pending": false, "invalidated": false, "visible": true}
  },
  "reachability": {"verdict": "EXHAUSTIVE", "target": "safe"}
}
```

### Ownership and artifact lifecycle

| Owner | Responsibility |
| --- | --- |
| CLI | Parse the opt-in command, load the selected package, apply limits, recheck snapshot and publish once. |
| Proposed `internal/induction` | Resolve the system and candidate vocabulary, select a region, build obligations, aggregate proof and diagnostic evidence. |
| `laws` | Check ordinary declarations under existing purity, termination, taint and fuel rules. No new proof rule. |
| `internal/verification`, `explore` | Execute witness checks and distinguish a reachable path from an arbitrary predecessor. |

The proposed handoff is `System → Region → Obligations → ProofResult`.
`System` fixes the typed declarations, input digest and ordered alphabet.
`Region` holds the immutable target and ordered surviving predicate IDs.
`Obligations` binds each typed goal to that region and source snapshot.
`ProofResult` records each checker outcome. A separate `StepWitness` contains
one concrete pre-state, event and post-state; it never carries a path.
Only the explorer supplies a `ReachabilityResult`. The reducer rejects mixed
snapshot or region IDs. Neither the candidate selector nor the CLI can set a
successful verdict by itself.

Follow [freshness proof generation](../../internal/freshness/proof.go): create
private files in an isolated package view, type-check, and call
`laws.CheckIndependent` with **all** generated names excluded from implicit
lemma discovery. Never emit `sample`, an explicit sibling rewrite or an
unproved helper law. Preserve authored declarations. Check output by parsing
its exact bytes again, comparing the typed theorem shapes and all selected
symbol identities against the frozen request, then rerunning ordinary
`go4t check` semantics. Checking some other true theorem is not enough.
The existing checker validates the laws; the generator and result aggregator
remain responsible for showing that these are the requested obligations.

Bind the input source closure, compiler identity, selected names, event order,
candidate origins, limits and generated file hashes to the report. Reuse the
v0.6.0 fingerprint convention, not a cache of prior proof results. A successful
`--emit-proof` writes original source, generated `.gt` declarations and a
non-source report into a fresh directory as one publication. It must pass
`go4t check DIR` without `prove`. Reject an existing output, output nested
inside the input, changed source or an incomplete final check. On failure
emit diagnostics only, never an apparently successful proof bundle.

## Implementation handoffs

* `internal/induction.System` is the immutable, checked model. Its owner
  resolves public `initial`, `step`, target and candidate functions, freezes
  original input bytes and derives the subject and region IDs. The CLI alone
  publishes the bundle after a snapshot recheck.
* Proof generation owns `Certify(system, selected, regionID) Proof` in
  `internal/induction` and the independent final checks. A complete result
  carries only a checked generated file, never a modified original file.
* Concrete diagnostics own `Observe(ctx, system, pool, limits)` in
  `internal/induction`. One compiled driver uses the typed model ABI and
  `verify/induction.Select`. Only a reproduced violation from `initial`
  may populate `Observation.Reachability` with a counterexample.
* The finite engine owns template generation and `Select`. It may discard
  candidates, never the requested predicate. It receives the same named
  fields as the checker, not synthesized expression strings from a caller.
  After elimination it may try smaller subsets within the shared budget;
  a retained subset must be checked again as one conjunction.
* The orchestrator alone chooses the final verdict. A bounded, incomplete
  or inconsistent result is not a certificate. No proof or diagnostic may
  mutate the model, access the network or depend on the other's verdict.

## Alternatives and consequences

Raising the BFS cap cannot remove the dependence on reachable graph size.
`k`-induction and IC3/PDR offer richer search but require distinct evidence
and resource contracts. A new DSL or solver-backed acceptance path would
increase the trusted surface before testing what the existing checker can
handle. Start with explicit candidates and bounded templates. Structural
induction on participant lists, assume/guarantee composition, positive trace
conformance and liveness are separate proposals.

## Measured consequences

All four [small models](../../cmd/go4t/testdata/induction) passed `prove`,
independent `check` of the emitted package and the positive `test` scenarios
on linux/amd64 with Go 1.22.12 and 1.27.5, without Z3. One development run
per toolchain, in milliseconds, including CLI startup and bundle output;
these are not benchmark claims. The reachable counts are from **separate**
`explore` runs. Branch counts include attempted proof splits, not just leaves
of the final certificate. Each final region took three checker passes.

| Model | Reachable | Proof branches | Diagnostic pairs | Candidates kept / tried | Go 1.22.12 ms | Go 1.27.5 ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Delivery | 6 | 59 | 377 | 1 / 24 | 266 | 319 |
| Two grants | 32 | 85 | 0 | 0 / 0 | 51 | 51 |
| Key inventory | 20 | 28 | 0 | 0 / 0 | 44 | 47 |
| Source evidence | 7 | 18 | 0 | 0 / 0 | 41 | 44 |

The delivery run used `--strengthen auto`. After four elimination rounds
and subset reduction, only `closed && pending => invalidated` remained.
The pair count includes repeated visits and confirmations. Without hints
the checker did not establish preservation, and the diagnostic identified
the unreachable predecessor above. With invalidation removed the shortest
reproduced trace was `Send, Fence, Arrive`. The other three models proved
directly without selection or BFS. These are separate, bounded models;
the proof of unrestricted execution length does not expand their state types.
The existing lifecycle and controller laws remain independent regression
checks, not new automatic proofs of nested models.
