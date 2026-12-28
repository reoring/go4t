# ADR 0027: Independent evidence for Go refactoring

Status: Accepted

## Context and options

A law between two handwritten models does not check the transcription. A
sample of executions does not establish induction. Putting a solver in the law
checker would expand its trusted base without checking the generated program.
Instead keep the proof rules unchanged and share only evidence contracts.
[0033](0033-proof-branch-fuel.md) adjusts resource accounting for wide proofs. The
compiler owns CLI integration, isolated builds, witness replay and reporting.
`verify/verify.go` defines results. Only PROVED and EXHAUSTIVE are successful
verification exits; the latter is relative to the declared domain. A bound,
unsupported input or inconclusive tool never silently switches to sampling.

## Contracts and ownership

* 0028: `verify/finite.Compare(original, generated any, domain verify.Domain)
  verify.Report` enumerates the generated input product lazily, compares
  executable Go values and records the first mismatch. `finite.Replay(original,
  generated any, inputs []any) verify.Report` rechecks concrete scalar witnesses.
  Missing infinite domains are unsupported. No result depends on extraction.
* 0029: `explore.Search[S comparable, E any](initial S, events []E, step func(S,E) S,
  safe func(S) bool, limits verify.Limits) verify.Report` searches breadth first.
  Equality is Go value equality for immutable comparable states. Events are the
  exported nullary Event constructors in declaration order. Retain predecessors,
  not a path per queue entry. A cut frontier is BOUNDED, not EXHAUSTIVE.
* 0030: `extract.Function(dir, name string) ([]byte,error)` consumes a typed Go
  package and emits a standalone go4t library of pure value functions. Resolve
  lexical bindings before single-assignment conversion. Reject effects, aliases
  through pointers, unsupported operations and recursive dependencies rather
  than approximating them. `extern.Loader` exports signatures, not bodies.
* 0031: `verify/gosem.Difference(original, generated map[string][]byte, left,
  right string) (verify.Formula,error)` independently lowers the two concrete Go
  sources to a disequality. `verify/smt.Solve(ctx context.Context, f verify.Formula)
  smt.Result` checks that query with Z3 ([0036](0036-verification-boundaries.md)).
  Scope: pure Bool and wrapping int64,
  never mathematical integers. UNSAT proves only the translated fragment; SAT
  needs executable replay. No shared lowering with extraction or laws.
* 0032: `examples/verified-projection` owns object interpretation,
  `examples/verified-lifecycle` owns world, observation, actions and transitions,
  `examples/verified-refinement` owns operation traces, observable order and
  cost. Each is a checked library, independent of the others. Rechecking a grant
  across an effect is not a duplicate read. External atomicity is an assumption,
  not a consequence of a pure law.

## Consequences

The independent engines and three models can be developed concurrently against
these contracts. Use the existing typed Go export path, not a second interpreter.
The compiler owns integration tests, mutations, budgets and replayable traces.
Compare against external controllers in disposable application-side fixtures;
keep their sources and dependencies outside the compiler. Record the count of
real scenarios separately from exhaustive comparisons of abstract decisions.
