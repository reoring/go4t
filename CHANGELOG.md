# Changelog

All notable changes to go4t. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). go4t is pre-1.0:
the grammar, standard library and Go ABI may change between minor versions.

## [Unreleased]

## [0.18.0] - 2027-01-02

### Added

- Write scalar synthesis requests with laws, `spec` clauses and independent
  invariants. Format and edit them without running a solver. With Z3,
  `synth --bundle` generates a checked implementation and evidence;
  `--check-bundle` checks the saved result against the original request
  without searching again. [Scope and example](docs/cli.md#publish-and-recheck-a-scalar-bundle).
- Synthesize finite history machines. `synth --interactive` asks about
  unresolved transitions and `synth --incremental` reuses candidate checks
  across revisions while rechecking each selected implementation.
- `diff` reports a shortest distinguishing history and checks upgrade and
  rollback compatibility, including event codes and saved Kubernetes objects
  when bindings and snapshots are supplied.
- `controller --machine-binding` generates a history operator and CRD in
  a consuming Go module. The [release approval example](docs/cli.md#release-approval-example)
  includes experimental contract synthesis tests, not a general contract CLI.
- Experimental `observe` and `amplify` reuse existing controller-runtime
  fake-client tests. Check deletion preconditions across exercised calls or
  replay a test with explicit changes. Run only on trusted local code.
  [Scope and examples](docs/cli.md#observe-and-amplify-go-tests).

## [0.17.0] - 2026-12-31

### Added

- `test --campaign` collects distinct, replay-confirmed failures and reports
  secondary findings separately. `--guide` prioritizes generated inputs and
  explicit schedules; `mutate --guide-survivors` probes a missed change.
- `explore --reach ... --analyze-vacuity` checks whether an invariant already
  follows from the state type. `--sensitivity` measures single-edge changes.
  `explore --history` checks what happened before a transition and reports
  histories that a state-only observation cannot distinguish.
- Go test fixtures can implement `replay.SnapshotAdapter` for `replay.Refine`.
  `replay.Separate` prices observation sets on the observed pairs.
  [Usage and limits](docs/cli.md#check-history).

## [0.16.0] - 2026-12-31

### Added

- `linearize --shrink core` isolates conflicting responses without erasing
  possible writes. `--check-core` rechecks the conflict and its necessity evidence.
- `simulate` schedules declared model actions with virtual time. `test --property`
  generates typed inputs. Both can record and replay their choices.
- `explore --reach` distinguishes an inactive requirement from one exercised
  on reachable states. `mutate --analyze-survivors` diagnoses missed changes
  without treating an unobserved difference as equivalence.
  [Usage and limits](docs/cli.md#check-activation).

## [0.15.0] - 2026-12-30

### Added

- `go4t linearize` checks a recorded history against a sequential specification.
  `--shrink prefix` locates the earliest response that cannot be explained.
- `go4t shrink` reduces safety traces and progress loops while preserving the
  violation. Go callers can also reduce typed inputs and record call boundaries.
- `go4t mutate` checks whether declared model changes produce the expected
  violations. `--suggest-laws` looks for checked laws lost by surviving variants.
  [Examples and limits](docs/cli.md#check-recorded-calls).

## [0.14.0] - 2026-12-30

### Added

- [`go4t discover`](docs/cli.md#discover-laws-of-a-transition-system)
  finds conservation, affine, conditional, modular and event balance laws
  directly from `initial` and `step`. No target predicate or solver is needed.
- `--emit-proof` writes ordinary checkable laws. `discover --check` also
  binds them to the model, tool and permissions. `--require` checks a
  separately reviewed selection of laws.
- `--baseline` compares fixed claims across revisions. A reported loss
  includes a replayed violating prefix. `--find-exceptions` and
  `--suggest-repairs` offer explanations, not automatic changes.

## [0.13.1] - 2026-12-30

### Added

- `go4t check --trace-rewrites[=LAW]` prints both sides of the goal after
  each explicit `rewrite`. If neither side changes, it also shows the
  instantiated pattern. Filtering the trace never skips other proofs.

## [0.13.0] - 2026-12-30

### Added

- [`go4t prove --engine cegar`](docs/cli.md#find-a-safety-proof-without-enumerating-detail-states)
  discovers inductive safety proofs for flat models with Boolean fields,
  wrapping integers and nullary enums, without enumerating all detail states.
  Reported counterexamples replay on the original model.
- `--emit-proof` produces ordinary checkable laws. `--check` also binds
  the proof to the selected model, property and input restrictions.
  `--require-simulation` adds a separate transition coverage check.
- `--backend hybrid` optionally uses Z3 for discovery, not for rechecking
  generated proofs. `--emit-discovery` records search diagnostics separately.

### Fixed

- `go4t fmt` keeps the parentheses in a pattern such as `a()` when
  dropping them would turn a constructor into a variable.

## [0.12.0] - 2026-12-30

### Added

- [`go4t abstract`](docs/cli.md#build-a-checked-quotient) builds a minimal
  deterministic model for selected invariants, observations, ordered effects
  and progress properties. `--check` independently verifies correspondence
  and the distinguishing tests against the original model.
- `--predicates auto` explains which fields matter. `--check-safety` reports
  safety violations separately from a successful abstraction.
- `explore --progress NAME --using-abstraction DIR` checks progress on a
  verified quotient and restores counterexamples on the detailed model.
- `replay.GenerateCommands` and `replay.ConformCommands` cover commands a
  stateful Go fixture can execute and report directly observed transitions
  separately from those traversed inside a command.

## [0.11.0] - 2026-12-30

### Added

- [`go4t explore --conformance NAME --emit-traces NEW_DIR`](docs/cli.md#compare-model-traces-with-go)
  generates a deterministic cover of reachable model transitions, including
  self-loops, and replays each trace before publishing the suite.
- `replay.Conform` compares Go observations, ordered reads, effects and
  optional call budgets. `replay.Distinguish` finds differences hidden by
  earlier histories, `replay.Shrink` minimizes a failing trace, and the
  experimental `replay.Suggest` proposes facts that separate observed cases.
- `replay.Unfold` and `replay.ConformLoop` map a checked temporal witness
  to a finite test. `verify/conformance.Refine` checks the relation between
  two finite deterministic models, independently of implementation testing.

## [0.10.0] - 2026-12-30

### Added

- [`go4t explore --progress NAME`](docs/cli.md#check-eventual-completion)
  checks whether a request always gets a response in a finite model. A
  counterexample contains a prefix and a repeatable loop for `--replay`.
- `--suggest-fairness` finds sufficient scheduling assumptions and shows a
  failing loop for each one-step weakening. Only `--fairness declared`
  applies the model's weak and strong fairness declarations. Verification
  contracts track external evidence separately from the model verdict.

## [0.9.0] - 2026-12-29

### Added

- [`go4t prove --population NAME`](docs/cli.md#verify-a-population-of-identical-workers)
  generates ordinary laws for any fixed positive number of participants
  following the same rule and any finite history of actions. Automatic
  strengthening can discover supporting conditions shared by all participants.
- `go4t explore --population NAME --size N` checks one fixed population.
  `--symmetry auto` merges states that differ only by participant renaming.
  Counterexamples retain concrete actor IDs for `--replay`.

## [0.8.0] - 2026-12-29

### Added

- [`go4t prove --composition NAME`](docs/cli.md#compose-guarantees-on-one-model)
  checks cooperating components on one transition model. It proves each
  guarantee across every event, checks that writers leave other components'
  fields unchanged, and can check a requirement at the instant of an effect.
  Automatic helper search uses the declared field groups. Reachable state
  and edge violations include a replayed event path.

## [0.7.0] - 2026-12-29

### Added

- [`go4t prove`](docs/cli.md#prove-inductive-safety) generates ordinary
  induction proofs for Boolean transition models. It can select supporting
  predicates, distinguish a failed induction step from a reachable violation,
  and save a proof package for independent `go4t check`.

## [0.6.0] - 2026-12-29

### Added

- [Verification contracts](docs/cli.md#verification-contracts) check that a
  native decision keeps required input distinctions, and let `synth --against`
  and `explore` report unresolved external assumptions separately from their
  verification results. The new `replay` Go package checks a confirmed model
  counterexample against an application test adapter.

## [0.5.0] - 2026-12-28

### Added

- **Check permissions and related decisions.** An `invariant` can now ask
  whether a policy permits the chosen action, or compare several calls on
  updates of the same record with a tuple of expected results. The compiler
  generates ordinary proofs for both. [Try the access example](docs/cli.md#plan-a-decision-and-check-independent-requirements).
- **Name a shared precondition.** A local Boolean helper can group required
  fields and their negations for use in `invariant` guards.

### Changed

- The 65,536-assignment budget for independent invariants now counts only
  inputs satisfying their guards. `premises` reports that count; the new
  `examined` field counts representative cases inspected for diagnostics.
  The full decision table, defining laws and proof limits are unchanged.

### Fixed

- `go4t check` now constructs a witness for supported conjunctions of Boolean
  fields instead of warning when a narrow precondition happens to miss the
  first 128 candidates. Other preconditions retain bounded diagnostics.

## [0.4.0] - 2026-12-28

### Added

- **Plan a decision automatically.** `go4t synth FILE.gt --plan auto`
  identifies fields that affect the answer and considers factoring the
  decision through one Boolean result. It keeps the original record type
  and checks the chosen implementation on the full input domain. A flat
  decision can still win. [Try the access policy](docs/cli.md#plan-a-decision-and-check-independent-requirements).
- **Check independent requirements.** In synthesis inputs, `invariant`
  checks the completed function without filling missing cases or choosing
  a result. The compiler generates missing proofs and preserves authored
  ones. A confirmed violation reports a concrete input and blocks output.
- **Inspect the evidence.** Plain synthesis reports the plan and independent
  checks on stderr. Native comparison includes `stages[].plan` and
  `obligations` in JSON. A failed requirement is distinct from a mismatch
  with the original Go function.

Both features work separately or together on a single nonempty flat record
of Boolean fields. Automatic planning cannot be combined with explicit
`stage` or `from` wiring. Existing row, assignment and proof limits still
apply. The `invariant` declaration does not change `go4t explore`.

## [0.3.0] - 2026-12-28

### Added

- **Generate a decision from laws.** `go4t synth` derives a function and
  checked proofs for finite inputs and results, including flat records of
  Booleans and payload-free enums. Missing or contradictory requirements
  produce a concrete input instead of a guessed default. [Start with four laws](docs/law-first.md).
- **Group related laws.** Share a target and an argument in `rules`, then
  use `when` to give several rows the same precondition. Matching rows must
  agree; changing their order cannot change the answer.
- **Keep an existing Go signature.** `go4t synth --against` generates a
  replacement for a supported pure Go function, including private types,
  without a go4t runtime dependency. Connect two decisions with a Boolean
  result, or use one stage. The CLI checks each finite decision and compares
  the complete Go results over the declared inputs before writing a new
  review directory. It never edits the original function. [Try a mismatch](docs/law-first.md#catch-a-wrong-law).
- **Generate Kubernetes reconcilers.** `go4t controller` combines application
  laws with the OwnedConfigMap or WebApplication policy. The separate
  [controller module](controller) includes examples of finalizer cleanup
  and a receiver that rejects stale operations. The application still
  supplies its API types, manager and permissions.

Native comparison executes Go code, including package initialization.
Use trusted packages only. `EXHAUSTIVE` covers the declared input domain,
not every possible Go value.

### Fixed

- `go4t fmt` preserves the distinction between a numeric selector on an
  integer literal, such as `(0).1`, and a floating-point literal (`0.1`).

## [0.2.0] - 2026-12-28

### Added

- **Verify existing Go decisions.** `go4t analyze ./...` lists extraction
  candidates. Mark a function `//go4t:verify` and use a relative `go:` import
  to check [sidecar laws](examples/direct-go) without replacing production Go.
  `go4t extract` writes a standalone go4t candidate.
- **Compare implementations.** `go4t verify --base REV` compares changed
  Go functions; `--against DIR` compares Go with a generated go4t export.
  Exhaust a declared finite domain or use optional Z3 for supported Bool
  and wrapping int64 operations. Solver witnesses must reproduce in Go.
- **Explore state machines.** `go4t explore` finds a shortest safety violation
  and can replay the trace or save it as a Go regression test. Reaching a
  search limit is not a proof.
- **Check observation freshness.** `go4t freshness` checks whether a guard
  survives intervening calls under a declared policy. Compare two versions
  or replay a pair of Worlds. See the [one-nanosecond example](examples/freshness).
- **`proof { auto }`** tries checked lemmas and case splits, with an optional
  Z3 fallback for whole scalar laws. See [proof assumptions](docs/laws-trust.md).
- `codegen.GeneratePackage` returns Go sources and the resolved mirror ABI.
  `extract.Session` reuses the active Go package within a fixed build.

- **Agent skill** (`skills/go4t-dev/SKILL.md`). Instructions for coding agents
  that write go4t: keep `decide` and its laws in go4t and the I/O in Go, how to
  state laws for a controller, and how to read `go4t check` failures. Its
  example is checked with the other documentation snippets.

- **Laws need less ceremony** ([ADR 0017](docs/adr/0017-law-declaration-surface.md)).
  A law without a proof is checked by `refl`; `} proof { tactic }` gives one
  inline; a law may carry several `requires` clauses, one per line; and a body
  may be a Bool expression (`{ a + 1 > a }`).
- **`absurd` and wider case analysis** ([ADR 0018](docs/adr/0018-tactics-absurd-and-case-analysis.md)).
  `absurd` closes a case the assumptions rule out, which makes preconditions
  over data usable (`requires isPending(s)`); a failed `refl` in such a case
  says so. `match` splits on any expression and on Bool, and `match e` with no
  arms closes every case.
- **Laws may quantify over types** ([ADR 0021](docs/adr/0021-polymorphic-laws.md)):
  `law appendNil[A](xs List[A]) { append(xs, Nil) == xs }`. `rewrite`
  instantiates the type parameters at each use.
- **Or-patterns and negative literal patterns** ([ADR 0020](docs/adr/0020-or-patterns.md)):
  `Pending(_) | Held => true`, `-1 | -2 => …`, nested and in tactic arms.
- **Int literal forms** ([ADR 0019](docs/adr/0019-lexical-traps-and-numeric-literals.md)):
  `1_000_000`, `0xFF`, `0b1010`, `0o755`, and `-9223372036854775808`.
- **Declaration conveniences** ([ADR 0022](docs/adr/0022-declaration-conveniences.md)):
  `type Row = {qty: Int}`; top-level `let maxQty = 1_000_000`; operator
  sections as call arguments (`map(xs, _ + 1)`); trailing commas in tuples and
  type arguments; diagnostics that name the right spelling when a parameter,
  `let` or record field is annotated in another construct's style.
- `float.minInt()` and `float.maxInt()` are ordinary definitions and may be
  used as bounds in laws.

- **`requires` on laws.** `law name(params) requires cond { lhs == rhs }` states
  a precondition; the proof starts with it assumed, and `rewrite` with such a
  law must establish it ([ADR 0012](docs/adr/0012-law-preconditions-and-order-reasoning.md)).
- **Unsatisfiable preconditions are reported.** A `requires` clause whose
  conditions contradict each other (`a < 5 && a > 7`) is an error instead of
  a vacuously true law; when no argument satisfying it is found in the
  candidate search, a failed proof says so and a successful one carries a
  warning ([ADR 0016](docs/adr/0016-requires-satisfiability.md)). A range can
  be written once as a `Bool` function and shared: `requires plausible(t, at, now)`.
- **Order reasoning for `Int` in laws.** Comparisons are decided by the
  total-order closure of the assumptions (transitivity, antisymmetry), and by
  linear reasoning where interval analysis proves no operand can wrap. `a + 1 > a`
  now proves under `requires a < 9223372036854775807` and stays unprovable
  without it.
- **Counterexamples for failed proofs.** When `refl` fails, `go4t check` searches
  for concrete arguments that make the two sides differ and prints them, or
  says that none was found and the proof needs a case split, rewrite or
  induction ([ADR 0013](docs/adr/0013-failed-proof-diagnostics.md)).
- **Structural models for `std/list` in laws.** Fourteen accumulator-based
  functions (`length`, `sum`, `product`, `count`, `reverse`, `zipWith`,
  `unzip`, `partition`, `flatten`, `intercalate`, `init`, `span`, `findIndex`,
  `indexed`) now reduce structurally in proofs, so `induction xs` works over
  the library functions directly
  ([ADR 0014](docs/adr/0014-structural-models-for-std-list.md)).
- **Warning for recursion go4t cannot bound.** A function that calls itself
  in a non-tail position with no argument that is a structural part of its
  parameter is reported: stack exhaustion is a fatal Go error, not a
  recoverable panic. `std/list` is tested on million-element lists
  ([ADR 0015](docs/adr/0015-unbounded-recursion-warning.md)).
- Fuzz targets for the lexer, parser and formatter; CI fuzzes each briefly.
- `examples/go-decision-template`: one go4t decision behind a Go API, as a
  copyable Go module.
- `docs/laws-trust.md`: what a proved law rests on and how each part is checked.
- `CONTRIBUTING.md`, `SECURITY.md`, this changelog; English summaries on the
  ADRs written in Japanese.

### Changed

- **Go API:** `verify/smt.Solve` returns `smt.Result`, not `verify.Report`.
  Use `Status` and `Model` for solver evidence, not a verification verdict.
- Revision comparisons check purity independently of go4t emission, so
  finite comparison also works for pure Go shifts. `--candidate` accepts
  the original function name or its Go export, including an `Fn` suffix.
- Freshness checks share compilation across obligations and versions.
  Each claim is proved independently; a finite search miss stays `UNKNOWN`.
- Checking and emitting an importable library no longer require a go4t `main`.
  Executable builds still require it; libraries export `Main()` only when declared.
- Generated Go now includes only dependencies reachable from the entry module,
  including the shims, converters and dictionaries its typed exports need.
- Failed proofs also try Int and String literals from the law and its callees,
  so a branch keyed on an application-specific value can yield a counterexample.
- **Breaking: a line cannot start with `-` where a statement could end.** It
  used to continue the previous line, so `let y = x` followed by `-y` meant
  `x - y`. It is now an error that says to end the previous line with `-` or
  write `(-x)`. `go4t fmt` already writes the parenthesized form.
- **Breaking: comparison operators do not chain.** `a < b == c` is an error;
  write `(a < b) == c`. `fmt` no longer drops those parentheses in a law body.
- The self-hosted compiler skips laws token by token instead of parsing them
  ([ADR 0023](docs/adr/0023-selfhost-erases-laws-by-token.md)), so law syntax
  can change without touching it.
- CI multiplies wall-clock benchmark budgets by `GO4T_BENCH_TIME_SLACK`
  (1.5): the budgets are recorded on a developer machine and GitHub's runners
  are slower and vary.

- `go4t build`/`run` of a program that binds many Go packages resolves their
  export data in one `go` invocation instead of one per package (248 → 1 for
  the client-go example; warm build 30 s → 9 s). `go4t run`, `test` and `eval`
  build their temporary binary with `-buildvcs=false`, so a commit in the
  enclosing repository no longer forces a relink.
- Law diagnostics print terms in source spelling: `now - at` instead of
  `(-1 * at#2) + now#3`; the `#n` suffix appears only for a real name clash.
- CI runs on the minimum supported Go (the `go` line in `go.mod`) and on the
  current stable release. Tests that bind newer standard-library APIs or
  third-party modules say which Go release they need and are skipped below it.
- `DESIGN.md` moved to `docs/history/DESIGN.md`; it is historical and
  `SPEC.md` is the only definition of current behaviour.
- The generated standard-library reach snapshot moved from
  `docs/adr/0001-laws-std-reach.md` to `docs/laws-std-reach.md`.

### Fixed

- A law's `requires` was not resolved in its declaring module: a
  module-qualified name in it was unknown, and an imported module's
  precondition could bind to a same-named function of the importing program,
  which accepted a false law.
- Go 1.27: generated shims referenced unexported type aliases of the bound
  package (`[]pkg.number`) and did not compile; they now spell out the
  aliased type.
- `go vet ./...` failed on Go 1.22: the committed `examples/typed-extern` shim
  had been generated with a newer toolchain and referenced
  `url.URL.AppendBinary`. Committed generated bindings are now produced with
  the minimum supported Go.
- README: the exported Go function for `freshness` is `decide.FreshnessFn`
  (the name `Freshness` is the type).

## [0.1.0] - 2026-11-05

First tagged release: the language, standard library, `go:` imports,
`--emit-go`, equational laws, LSP server and self-hosted compiler as described
in `SPEC.md` at that tag.

[Unreleased]: https://github.com/reoring/go4t/compare/v0.18.0...HEAD
[0.18.0]: https://github.com/reoring/go4t/compare/v0.17.0...v0.18.0
[0.17.0]: https://github.com/reoring/go4t/compare/v0.16.0...v0.17.0
[0.16.0]: https://github.com/reoring/go4t/compare/v0.15.0...v0.16.0
[0.15.0]: https://github.com/reoring/go4t/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/reoring/go4t/compare/v0.13.1...v0.14.0
[0.13.1]: https://github.com/reoring/go4t/compare/v0.13.0...v0.13.1
[0.13.0]: https://github.com/reoring/go4t/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/reoring/go4t/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/reoring/go4t/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/reoring/go4t/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/reoring/go4t/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/reoring/go4t/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/reoring/go4t/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/reoring/go4t/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/reoring/go4t/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/reoring/go4t/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/reoring/go4t/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/reoring/go4t/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/reoring/go4t/releases/tag/v0.1.0
