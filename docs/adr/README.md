# Architecture decision records

One file per decision, numbered in the order they were taken. Each records
the context, the options considered, the decision, and its measured
consequences; where an ADR has been implemented the status line names the
commit. SPEC.md states the resulting rules; an ADR explains why.

ADRs written in Japanese carry an English summary.

| ADR | Decision | Status |
| --- | --- | --- |
| [0001](0001-equational-laws.md) | Equational laws (`law` / `proof`) are checked by a layer separate from the type system | Accepted |
| [0002](0002-laws-map-and-diagnostics.md) | `Map` is modelled symbolically in laws; stuck-term diagnostics | Accepted |
| [0003](0003-import-time-go-bindings.md) | `import "go:…"` binds Go packages at build time; bindings are cached, never committed | Accepted |
| [0004](0004-laws-float-bearing-data.md) | Float-bearing data types may be law universals; Float values stay unreachable | Accepted |
| [0005](0005-io-tail-lift.md) | A pure expression in an `IO`-expected position is lifted (`ioPure` elision) | Accepted |
| [0006](0006-generic-go-functions.md) | Generic Go functions are instantiated per call site | Accepted |
| [0007](0007-sampled-laws.md) | `sample(N)` laws are tested, not proved, and cannot serve as rewrite lemmas | Accepted |
| [0008](0008-direct-style-io.md) | IO lowers to direct style; value representation measurements | Accepted |
| [0009](0009-cross-package-upcasts-and-lock-values.md) | Upcasts across direct imports; shims take addresses instead of copying lock-bearing values | Accepted |
| [0010](0010-scalar-implementer-upcasts.md) | Named scalar/collection implementers are upcast sources (`client.inNamespaceAsListOption`) | Accepted |
| [0011](0011-lossless-boundary.md) | The Go boundary never converts lossily: JSON is a view, in-out pointers are `Ref[T]`, errors cross as `GoError` | Accepted |
| [0012](0012-law-preconditions-and-order-reasoning.md) | Laws may state a `requires` precondition; Int order reasoning is decided only where it is wrap-free | Accepted |
| [0013](0013-failed-proof-diagnostics.md) | A failed `refl` searches for a counterexample and prints terms in source spelling | Accepted |
| [0014](0014-structural-models-for-std-list.md) | Accumulator-based `std/list` functions get structural models in laws | Accepted |
| [0015](0015-unbounded-recursion-warning.md) | Warn on non-tail self-recursion that no data structure bounds | Accepted |
| [0016](0016-requires-satisfiability.md) | A `requires` clause must be satisfiable, and the checker says when it cannot tell | Accepted |
| [0017](0017-law-declaration-surface.md) | Law declarations: optional and inline proofs, several `requires`, predicate bodies | Accepted |
| [0018](0018-tactics-absurd-and-case-analysis.md) | Tactics: `absurd`, case analysis on expressions, Bool cases, bare `match` | Accepted |
| [0019](0019-lexical-traps-and-numeric-literals.md) | A leading `-` is rejected, comparisons do not chain, Int literals get separators and bases | Accepted |
| [0020](0020-or-patterns.md) | Or-patterns and negative literal patterns | Accepted |
| [0021](0021-polymorphic-laws.md) | Laws may quantify over types | Accepted |
| [0022](0022-declaration-conveniences.md) | Record shorthand, top-level `let`, bare operator sections, trailing commas, spelling hints | Accepted |
| [0023](0023-selfhost-erases-laws-by-token.md) | The self-hosted compiler skips laws token by token and follows the lexical rules | Accepted |
| [0024](0024-literal-seeded-counterexamples.md) | Bounded counterexample search includes literals from the law and its callees | Accepted |
| [0025](0025-optional-library-entry.md) | Only executable output requires `main` | Accepted |
| [0026](0026-reachable-binding-output.md) | Check and cache whole Go packages; emit only reachable declarations and companions | Accepted |
| [0027](0027-verification.md) | Independent evidence for Go refactoring | Accepted |
| [0028](0028-finite-domains.md) | Finite domains | Accepted |
| [0029](0029-exploration.md) | Reachable states | Accepted |
| [0030](0030-extraction.md) | Extract a typed Go subset | Accepted |
| [0031](0031-translation-validation.md) | Validate concrete Go translations | Accepted |
| [0032](0032-refinement.md) | Observations, traces and cost | Accepted |
| [0033](0033-proof-branch-fuel.md) | Bound individual proof paths and total work | Accepted |
| [0034](0034-direct-go.md) | Check annotated Go decisions and compare revisions without production dependencies | Accepted |
| [0035](0035-freshness.md) | Check signed observations across environmental interference | Accepted |
| [0036](0036-verification-boundaries.md) | Separate evidence, analysis and executable verification | Accepted |
| [0037](0037-finite-law-synthesis.md) | Synthesize a finite decision from its laws and check the emitted program | Accepted |
| [0038](0038-controller-recipes.md) | Generate a reconciler from a reusable controller recipe and local laws | Accepted |
| [0039](0039-controller-composition.md) | Compose checked controller libraries into one WebApplication reconciler | Accepted |
| [0040](0040-finite-record-synthesis.md) | Synthesize a decision over a finite observation record without changing the Go ABI | Accepted |
| [0041](0041-native-go-synthesis.md) | Generate a decision with the original Go signature and compare both executable bodies before publication | Accepted |
| [0042](0042-grouped-laws-and-lifecycle.md) | Group finite laws without precedence and compose a reusable retirement decision | Accepted |
| [0043](0043-observation-planning.md) | Derive field projections and an optional Boolean split from one complete decision | Accepted |
| [0044](0044-independent-obligations.md) | Check independent safety and positive requirements without hand-maintained case splits | Accepted |
| [0045](0045-guarded-relational-invariants.md) | Project guarded inputs and check permissions and multiple calls on one observation | Accepted |
| [0046](0046-verification-contracts.md) | Check projection fidelity, track external assumptions and replay failures against Go | Accepted |
| [0047](0047-inductive-invariant-verification.md) | Prove transition safety by induction and separate one-step witnesses from reachable failures · [Roadmap (日本語)](../roadmap-v0.7.0.ja.md) | Accepted |
| [0048](0048-compositional-verification.md) | Compose checked guarantees by simultaneous induction, prove writer frames and diagnose state and edge violations | Accepted |
| [0049](0049-parameterized-verification.md) | Separate fixed-size symmetry reduction from structural proofs over arbitrary populations | Accepted |
| [0050](0050-temporal-verification.md) | Check finite response properties and synthesize sufficient fairness assumptions | Accepted |
| [0051](0051-trace-conformance.md) | Compare model and implementation histories, required observations and effects | Accepted |
| [0052](0052-checked-behavioral-abstraction.md) | Check a behavioral quotient and explain its distinctions | Accepted |
| [0053](0053-symbolic-abstraction-and-cegar.md) | Search for a safety proof without enumerating detail states | Accepted |
| [0054](0054-mathematical-law-discovery.md) | Test discovery, concrete loss witnesses and candidate repairs on transition tables | Experiment |
| [0055](0055-law-discovery-implementation.md) | Discover and independently check laws from typed transitions | Accepted |
| [0057](0057-counterexample-verification.md) | Attribute and shrink failures, check recorded histories and evaluate mutation plans | Implemented |
| [0059](0059-verification-adequacy.md) | Replay generated choices, isolate conflicting responses and check verification coverage | Implemented |
| [0061](0061-guided-verification.md) | Guide trials, collect confirmed findings and distinguish hidden histories | Implemented |
| [0065](0065-synthesis-frontend.md) | Parse, type and edit non-executable synthesis inputs without searching for a body | Proposed |
| [0066](0066-checked-scalar-synthesis.md) | Synthesize a single checked scalar behavior from typed requirements in memory | Proposed |
| [0067](0067-scalar-bundle-recheck.md) | Publish a versioned scalar bundle and recheck the saved implementation without search | Integration |
| [0068](0068-history-machine-synthesis.md) | Derive a complete finite transition table and recheck the emitted machine against its history model | Integration |
| [0069](0069-history-operators.md) | Bind a checked event history to a namespaced CRD and a single controller sink | Integration |
| [0070](0070-history-api-compatibility.md) | Compare generated history API contracts and replay stored objects in both directions | Integration |
| [0071](0071-interactive-history-synthesis.md) | Resolve history ambiguity through minimax questions and recheck explicit answers | Integration |
| [0072](0072-incremental-history-synthesis.md) | Reuse per-table observations across revisions and freshly certify the result | Integration |
| [0073](0073-test-observation.md) | Observe existing fake-client tests and amplify selected branches | Experimental |

The [standard-library law reach report](../laws-std-reach.md) is a generated
snapshot maintained by `laws/taint_reach_test.go`, not a decision record.

Reading order for the Go boundary: 0003 → 0006 → 0009 → 0010 → 0011. For
laws: 0001 → 0002 → 0004 → 0007 → 0012 → 0016 → 0013 → 0014 → 0017 → 0018 → 0021.
For surface syntax: 0019 → 0020 → 0022 → 0023.
