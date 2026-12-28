# ADR 0044: Check independent requirements without prescribing the decision tree

Status: Accepted for the finite profile. Companion to [0043](0043-observation-planning.md).
No new proof rule, trusted solver, controller profile or production rollout.

## Context and decision

A compiler can faithfully implement a wrong requirement. In the reported
Neon Continuity trial, changing normal publication to `Wait`, or preservation
during disconnection to `Wait`, still gave a complete, provable specification.
Independent laws and comparison with an older **model** caught both changes.
Six of seventeen existing proof scripts reportedly needed edits after the
implementation changed. In [ChangePreview](0041-native-go-synthesis.md#measured-consequences)
four mistakes survived synthesis but disagreed with the original **Go**.
These are different kinds of evidence; neither implies the other.

Adopt the separation already exercised by the [WebApplication progress check](0040-finite-record-synthesis.md#webapplication-acceptance-oracle)
without requiring a controller recipe. The author owns two sets of statements;
the compiler owns the tactics it generates for them. **Choose an implementation
using only the first set. Freeze it. Check the second set against that same
implementation.** No newly inferred requirement can make a gap disappear.

| Question | Input | May determine a result? | Success means |
| --- | --- | --- | --- |
| What should the function return? | Existing synthesis `law` and `rules` rows | Yes | Exactly one result per input and checked defining proofs. |
| What must never happen? | Proposed `invariant` | No | The stated property holds under its own guards. |
| When must a positive action be selected? | A separately named `invariant` | No | A nonempty class of observations requires that action. Not temporal liveness. |
| Does the candidate preserve prior behaviour? | Independent old model or original Go, with its own input contract | No | Agreement on the reported domain, not correctness of the old behaviour. |

## Authoring contract

Additions to the [0043 example](0043-observation-planning.md#decision-keep-one-public-function):

```text
invariant revokeWins(o Seen)
  requires o.revoked
{
  decide(o) == Withdraw
}

invariant canPublish(o Seen)
  requires !o.revoked && !o.fault && !o.replaced
  requires o.ready
{
  decide(o) == Publish
}

invariant preservesConnection(o Seen)
  requires !o.revoked && !o.fault && !o.replaced
  requires !o.ready && o.connected
{
  decide(o) == Preserve
}
```

This is **synthesis input**, not executable v0.3.0 syntax. In that
example the respective guard counts are 64, 8 and 4 out of 128. If `publish`
is deleted, `canPublish` cannot supply its missing result. If `publish`
requires `Wait` instead, the table remains unique but `canPublish` fails.
If `publish` and another defining row require different results on the same
input, report `CONFLICT` before checking obligations. No hidden priority.

* In `ParseSynth` only, recognize a contextual top-level `invariant` followed
  by an ordinary law declaration tail. It has the same binder, `requires`,
  body and optional proof syntax as a [law](../../SPEC.md#65-laws-and-proofs).
  Do not reserve it globally or change the meaning of `explore --invariant`.
  `rules` and existing `law` retain their v0.3.0 role. No automatic role
  assignment from a name, a comment or the shape of a proof. A separate
  `progress` keyword adds no semantics here.
* Start with one flat Boolean record target. Require one binder of the same
  type, one direct call on that whole binder, and signed Boolean field guards
  as in 0040. The automatic fragment admits `decide(o) == value` with a
  type-correct literal, constructor or direct field; a Bool target can also
  be asserted or negated as a predicate. For a negative enum property use
  an exhaustive Bool-valued `match` on the call with one explicit arm per
  nullary constructor and literal Bool results. No wildcard, overloaded
  inequality, helper calls or new interpretation of `Eq`. Check result types
  and every arm before any finite evaluation. Unsupported obligations fail
  explicitly; keep more general laws in the ordinary checked consumer until
  their syntax and proof path have been validated. Do not paraphrase them
  into weaker properties to improve the score.
* `invariant` is optional for compatibility and independent of `--plan auto`.
  Zero obligations means **none requested**, not an independent safety pass.
  An input with obligations but no defining laws is invalid. Require distinct
  names across both roles and generated row names. Bind a proof to exactly
  one statement. Reject duplicate proofs, samples, unsatisfiable premises and
  unknown names. Use the original binder, clause order, predicate/equation
  distinction and source spans, even if the planner drops a field.
* The output remains one ordinary library. Lower `invariant` to `law` with
  the identical proposition and a checked proof. Keep role and provenance in
  synthesis metadata, not a new runtime declaration. Check each authored
  statement exactly once in the emitted list, in source order after expansion.
  The artifact can be checked without the planner. Its ordinary law syntax
  alone cannot recover the two original roles; retain the synthesis input.

## Two separate gates, one immutable candidate

At [v0.3.0](https://github.com/reoring/go4t/tree/09053a1284193d0fd34e6dd09c766af49d7c146f),
[`resolveExpanded`](../../internal/synth/analyze.go#L60) treats every law as an
[equation](../../internal/synth/analyze_laws.go#L65). [`Emit`](../../internal/synth/emit.go#L13)
fills only missing proofs. [`recordProof`](../../internal/synth/emit_record.go#L38)
uses a record pattern and follows field splits of the actual decision. It
cannot assume every future selector is a direct `ast.Field`. The
[final check](../../internal/synth/emit_check.go#L17) intentionally has no
access to the solved table. Keep that last property.

1. **Resolve roles once.** The synthesis parser keeps a role and span per
   declaration, without making roles visible to executable code. Validate the
   shared namespace and shape. Maintain two disjoint, ordered lists linked to
   the original declarations by identity. Only defining equations reach `solve`,
   grouped applicability, support, cut selection, cost and defining proof search.
   An obligation may read a field the decision ignores. Never add its guards
   to the decision domain. Perform syntax/type hygiene up front; do not let a
   later property failure mask a valid coverage diagnostic.
2. **Certify the defining program first.** Construct the ordinary candidate
   with defining laws and their proofs only. Run statement preservation,
   type checking and `laws.CheckProgram` in isolation. A defining proof may
   not rely on a postcondition, even via `auto` or a later declaration.
   Freeze the exact typed signature, decision body and defining proofs. An
   alternate 0043 shape may be tried only before this boundary. No obligation
   is an assumption and no obligation failure triggers replanning.
3. **Check independent claims.** Generate one proof per missing obligation
   from its own statement and the frozen function. Check it without assuming
   sibling obligations. For the first profile, isolated checking uses the
   frozen defining program plus that obligation only. An explicit proof may
   invoke an already proved defining lemma, not another obligation. Reject
   dependency cycles. Record that dependency; independence of the *claim*
   does not require a second trusted proof engine. The generated strategy
   below needs no author-supplied lemma or SMT result.
4. **Reassemble and check the bytes that will ship.** Compare the entire
   reparsed declaration sequence to the expanded input, including all guards,
   predicate syntax, match scrutinees, patterns, literals, operator identities,
   authored tactics and proof names. Only the documented `invariant` → `law`
   lowering, target body and missing proofs may differ. Compare the final
   body and defining proofs structurally to the frozen ones too, ignoring
   spans only. Extend the restricted comparator; reject unknown AST nodes
   rather than relying on two identical formatter renderings. Recheck the
   final source with the ordinary parser, types and law checker. A standalone
   `go4t check` must succeed. No table, planner annotation or cached verdict
   may stand in for these checks.
5. **Execute separately.** Native mode retains [0041's independent gates](0041-native-go-synthesis.md#independent-comparison-and-publication)
   on the checked program and unchanged Go reference. The review bundle must
   include the same checked source and hashes. A model comparison is a
   separate experiment; never label it `CompareRaw` against product Go.

### Generating replaceable proof scripts

The stable interface is the **statement**, not a promise that a hand-written
case split remains valid for every future implementation. Never erase, repair
or silently replace an explicit proof. Authors can opt in once by moving a
claim to `invariant` and omitting its old tactics; preserve the old source for
comparison. Count that migration separately from edits after regeneration.

* For each omitted proof, resolve the proposition's read set and guard-pinned
  facts against the **original** binder. Enumerate satisfying inputs in full
  declaration order to find a premise witness and, if present, a failing row.
  This is diagnostic search, not a new proof tactic. Evaluate the reparsed
  function and obligation independently of the optimizer's cofactor vectors.
  Confirm a reported counterexample by evaluating that same ground instance
  through the ordinary evaluator. If the evaluators disagree, stop as an
  internal error. Never treat a stuck proof as a refutation.
* Build an ordinary script with fresh record binders. Try `refl` when the
  goal reduces under the current assumptions. Otherwise refine an undecided
  Boolean fact needed by the goal or a residual decision, using exhaustive
  `match` or `if`. Prefer fields that close a whole residual branch, then
  declaration order. A composite cut selector is not a field: descend to
  its unresolved original inputs, or split the expression with the existing
  checker only if it is still undecided. Include fields used only on the
  right or in the predicate. Do not split a pinned Bool or forget the other
  arm. A contradictory branch needs checker-accepted `absurd`. Stop with
  `UNKNOWN` if no checked script fits. For example, the `revokeWins` proof
  should not enumerate every valuation of `logged` and `retry`.
* A constant residual result is a hint to try closing a branch, **not** a
  license to omit it. Do not generate thousands of ground lemmas as a way to
  reset fuel. Respect [0033](0033-proof-branch-fuel.md): 10,000 steps per path
  including ancestors, 100,000 per proof. Charge every printed tactic and
  repeated arm to the shared 131,072-node emission bound. Cap diagnostic
  enumeration at 65,536 additional obligation assignments per input file,
  counted before guards (17 × 2,048 = 34,816). Separate it from the defining
  budget so adding an invariant never changes the selected function. Bound
  proof search itself: at most one refinement tree per attempted body and
  statement, with a shared 131,072 visited-node search allowance per attempt
  over the file; charge speculative branches even if not printed. Preflight
  all products. Share frozen parsed inputs where possible, not unchecked
  proof success. Report checking time separately from generation time.
* Reuse [ordinary tactics](../../SPEC.md#65-laws-and-proofs) only. Do not
  change `proof { auto }`, its solver fallback, or [what is trusted](../laws-trust.md).
  Never turn sampling, a BDD terminal or row equality into a proof. If the
  normalizer itself still exhausts fuel, record the first failing law, path
  and stage. That is an unmet target, not justification to increase limits.

### Diagnostics and evidence

Plain `synth` reserves stdout for source. Failures exit nonzero, leave any
previous `-o` untouched and name the phase, statement and original span.
Native mode adds `obligations` to the existing [report](../../internal/nativesynth/run.go#L35)
when requested. Per claim record name, premise count, proof origin (authored
or generated), status and any confirmed input, expected property and actual
result. Distinguish missing evidence from a count of zero. Never print
`SYNTHESIZED` as the final plain success until every requested check passes.

| Event | Diagnostic or native evidence | Publication |
| --- | --- | --- |
| Gap or conflicting definitions | Existing `UNDERSPECIFIED` / `CONFLICT` with defining witnesses. Claims not run. | No |
| Empty premise or invalid statement | Input error at the claim, not a vacuous proof. | No |
| Confirmed false property after a unique definition | `phase=obligations`, name and witness; native `verdict=COUNTEREXAMPLE`. No claim about Go execution. | No |
| Failed authored tactic, unsupported profile, fuel or search limit | Preserve the original cause; `UNSUPPORTED` for shape, `UNKNOWN` for inconclusive proof, `BOUNDED` for native deadline. | No |
| Checked claims but differing Go return | `phase=raw`, existing `COUNTEREXAMPLE` with raw input and both outputs. | No |
| All requested gates complete | Checked source; for native require `EXHAUSTIVE` and every expected count. | Yes |

Use typed phase and cause internally, not a match on diagnostic prose. In
native evidence `synthesis` describes the defining gate only; the outer
verdict and phase control publication. Do not publish a failed bundle just
to preserve diagnostics. On an early stop, exercise other independent oracles
in separate negative tests without disabling any production gate.

## Acceptance and measurements

The following are **acceptance criteria**, not claims that every target
was met. Pin the compiler, inputs, old model, Go toolchain and source of
each expectation. The Neon report is the baseline. The original private
fixtures are not shipped here. Do not invent missing clauses or attribute
every conversion line to projection.

### Compiler fixtures, independent of application code

1. Use the complete 0043 policy and three claims above. Compare the source
   row sets, reference answers, checked exports and native cores on all 128
   observations. Toggle `logged` and `retry` separately. Assert 64, 8, 4
   premise witnesses. Require an unambiguous plan report. Exercise both the
   flat and cut lowering directly in package tests even if the cost model
   chooses flat. Reverse rule order and rename binders. Add an invariant that
   alone reads `logged`; adding or removing it must not alter the decision,
   supported axes, witnesses of definition errors or chosen plan.
2. Delete or contradict `publish`, then change only its result to `Wait`.
   Require respectively a gap, a conflict and a failed positive obligation.
   Test constant functions, overlapping equal rows, a field-valued result,
   two versus three residual vectors for a proposed cut, inverted bit wiring,
   swapped same-typed inputs, tampered statement or selector, malformed or
   missing evidence and a false predicate with no model mismatch. An authored
   failing proof must fail even if a generated proof would succeed.
3. Test exact and one-over limits for original rows, assignments, search,
   emitted nodes and proof fuel. Optional search truncation may keep a fully
   validated flat plan; mandatory work truncation cannot pass. Verify default
   scalar, record, grouped, manual-stage, controller and ordinary `check`
   behaviour, including ordinary uses of the identifier `invariant`.

### Neon Continuity benchmark

| Measurement | Reported baseline | Target for adoption |
| --- | ---: | --- |
| Policy and types + input conversion | 47 + 32 = 79 lines | At most 40 handwritten lines, zero mechanical projection lines |
| Hand-authored cut | 1 (32 and 128 local rows) | One authored decision, zero manual cuts, unchanged checker limits |
| Existing safety propositions | 17 checked; 6 scripts adjusted | Same 17 propositions checked, zero manual script edits on regeneration |
| Old-model differential | 1,024 matches | Preserve the exact original input mapping and all 1,024 comparisons |
| Full flag product | 2,048 cases passed | 2,048 cases against independently stated expectations |
| Generated implementation and proof | 353 lines | Report bytes, nodes, proof work and time; no size-only pass |

* First reproduce the unsplit limit and the hand split on pinned v0.3.0.
  Identify the failed phase and which flags or transformations the old
  1,024-case mapping covers. Do not double that evidence by duplicating inputs.
  Fix a comparison manifest of claim names, binder types, guards and bodies;
  compare normalized ASTs modulo alpha-renaming and spans, never implication
  in only one direction. Keep all claims in the acceptance set even if one
  is outside this proposal. Such a claim blocks the 17/17 milestone.
* Measure the same source boundaries before and after: nonblank policy,
  declarations, semantic bindings, bridge functions, directives and wiring,
  including moved code. List comments, data domains, independent laws and
  authored proofs separately, including the one-time migration. Use the
  same counting convention on the old 50-line model. Removing 32 lines alone
  leaves 47, **not 40**. Do not count wrapping tricks, erased semantic choices
  or hiding code in a fixture as a saving. Report a missed target honestly.
* Remove the disconnection case, add a contrary publication requirement,
  change normal publication to `Wait`, then preservation to `Wait`. Require
  the first two synthesis diagnostics and both independent refutations. Use
  the original harness separately to confirm both behavioural changes. Verify
  a real success, a real withdrawal and simultaneous hazards. Avoid naming a
  product equivalence result until an original Go function, domain and full
  return-value comparison actually exist. If unavailable, report **model
  only**. No change to a deployed controller is part of this benchmark.

### ChangePreview regression and scope

Keep the [0041 baseline](0041-native-go-synthesis.md#measured-consequences):
three original Go functions, 27,677 raw comparisons, 24 unit and three envtest
cases, five ordered client traces, all 16 measured paths at zero allocations,
and four negative variants. Use the existing manual split where applicable.
Compare timings against a same-run control. Report any projection savings
separately from semantic `fact`/`yield` declarations. Neither these checks nor
Neon proves API freshness, fencing, temporal progress or arbitrary Go inputs.
Publication/Visibility integration and asynchronous exploration stay separate.

## Measured consequences

The [access policy](../../cmd/go4t/testdata/access/policy.gt) produced three
checked obligations with 64, 8 and 4 satisfying inputs. Deleting the positive
case, adding a contrary case and changing the only answer yielded respectively
a gap, a conflict and a confirmed obligation counterexample. Swapping Go
results instead failed the independent raw comparison. The example was
checked on Go 1.22.12 and 1.27.5.

### Continuity: model only

The retained unsplit input reproduced v0.3.0's 10,000-step failure on
`outageExact`. With `--plan auto` on Go 1.27.5 linux/amd64 it synthesized
as one decision without a fuel increase. Its 15 defining proofs contained
47 `refl` leaves. The reported combined cost was 950 nodes; generated source
was 293 lines / 6,700 bytes versus 353 lines for the two prior stages.
One warm run took 26 ms to synthesize including checks and 22 ms to check
the resulting file separately. These are not runtime decision latencies.

* All 1,024 old-model inputs matched. Two capacity values map to the same
  flag, leaving 768 distinct represented rows. The original oracle checked
  the other 1,280 separately (wait unless a hazard requires withdrawal).
  All 2,048 passed. Both completeness mutations and both incorrect policies
  were detected. The latter two passed synthesis, then failed the independent
  laws and compiled differential test.
* The **previous split's** suite of 17 propositions and proof scripts passed
  unchanged. The original pre-migration suite has identical propositions but
  six scripts still get stuck. These are ordinary downstream laws on nested
  records, updates, sums and tuples, not 17 automatically generated `invariant`
  scripts. The checker's bounded premise search also warned about six narrow
  guards. Exact counting found 16 satisfying inputs for each of three guards
  and one each for the other three.
* Using the original physical-line convention, policy/types went from 47 to
  36 lines and the bridge from 32 to 22: **79 to 58**. Counting nonblank lines
  instead gives 68 to 51 (one comment in each). There is no hand-authored
  stage or inter-stage copy. The remaining conversion from the model's
  nested observations to flags still includes direct copies and semantic
  choices. The 40-line and zero-conversion goals were **not met**. Revisit
  typed nested projection only with an explicit contract for those choices.
  No original product-Go equivalence was established.

### ChangePreview: unchanged explicit stages

At the same application revision (`74fda2b3e2`), the existing explicit
bindings still matched the three Go decisions on 27,677 inputs. Both
overlays passed 24 unit tests and three envtests. Five client traces matched,
all 16 measured paths allocated zero times and all four incorrect candidates
failed raw comparison. Median of three 200,000-call samples of the preview
decision: 5.503 ns/op original, 7.645 ns/op generated. This is a compatibility
control, not a speedup or an automatic split of the 13-bit policy.

## Implementation sequence and alternatives

1. Freeze shared contracts first: source identity and role, immutable table,
   flat/cut plan, cost counters, typed failure and report extensions. Specify
   the accepted grammar and compatibility in `SPEC.md` with implementation,
   not as a claim that this release already accepts it.
2. With those boundaries fixed, `parser` owns contextual syntax;
   `internal/synth` analysis owns role separation, full row evidence and
   planning; its emitter owns body construction, tactics, statement comparison
   and ordinary rechecking. Keep proof generation distinct from proof checking.
   `codegen` owns native lowering, `internal/verification` compiled parity,
   `internal/nativesynth` phase aggregation, `cmd/go4t` dispatch and atomic
   publication. Do not make the finite planner depend on Go packages or I/O.
3. Integrate the public fixtures and negative cases before private trials.
   Retain the opt-in until the gates are met; keep the old decision available
   for comparison. An independent reviewer should be able to replay every
   acceptance claim with the saved inputs, not just a dashboard total.

### Integration contracts

* `Analyze` returns `Table.File` with lowered `law` declarations and an
  immutable `obligations` name set after checking names and roles. Spans
  and the separate proof declarations remain in source order.
* `planChoices(t *Table) ([]decisionPlan, error)` returns a flat and at
  most one cut candidate. `validateDecision(t *Table, root ast.Expr,
  report *PlanReport) error` independently checks both original and reparsed
  trees. `inspectClaim(t *Table, root ast.Expr, law *ast.LawDecl,
  report *ObligationReport) error` checks the frozen function and confirms
  any witness. Neither can accept a proof.
* `emitter.recordProof` builds checked tactics on either tree. The emitter
  coordinator freezes defining output and calls the ordinary checker plus
  `checkFrozen(frozen, final []byte, obligations map[string]bool) error`.
  Use `laws.CheckIndependent` to exclude implicit sibling lemmas and reject
  explicit sibling dependencies; check the final output normally as well.
* `EmitWithPlan(t *Table, auto bool) ([]byte, Evidence, error)` returns
  the source and evidence. A typed `Failure` carries `Phase` and `Outcome`.
  Plain `Emit` uses the same gates without automatic planning. Native requests
  carry `AutoPlan`; the stage report owns `plan` and the outer report lists
  `obligations`. CLI output and failure policy remain with the coordinator.
* The native generator consumes only the checked nested `match` expression;
  no new ABI, auxiliary Go function or evaluator is required for a cut.

**Rejected:** using invariants to finish incomplete tables; optimizing for
which candidate passes the assertions; treating an always-deny policy as
progress; rewriting a failed user proof automatically; trusting generated
lemmas or a second evaluator instead of `check`. An external test suite alone
cannot establish a universal law; a checked law alone cannot establish that
the policy is the right one.
