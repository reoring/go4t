# ADR 0036: Separate evidence, analysis and executable verification

Status: Accepted

## Context

A model satisfying a query is not necessarily an executable counterexample.
A Go body can be isolated without emitting a go4t file. A generated ABI has
already been resolved before its callers see the Go text. Reconstructing
these distinctions in each command couples independent checks to CLI details.

## Decision and ownership

Keep the CLI, JSON verdicts and proof rules unchanged. Replace the Go solver
return type, not the report format. Share data and execution plumbing, never
lowering between Go translation validation, extraction and law checking.

* `verify/smt.Solve` returns `smt.Result`: only `UNSAT` establishes absence
  of a difference. `SAT` supplies a model for guard evaluation or executable
  replay. Neither a solver model nor a missed finite freshness witness is a
  successful verification. Only PROVED and EXHAUSTIVE are successful exits.
* `extract.Package` owns typed purity and reachability analysis. `Original`
  preserves source bodies without generating go4t. Extraction retains its
  additional representability checks. Both reject effects and recursion.
* `extract.Session` (zero value ready) owns `Select(path) (gosource.Package,
  error)` and `Load(path) (*Package,error)` for one command with fixed build
  settings. Reuse selected syntax and types across roots, never across
  snapshot directories or runs. File selection still checks build membership.
* `codegen.GeneratePackage(prog, goPackage, dir, options)` takes the same
  arguments as GenerateInDir and returns `(GeneratedPackage,error)`. Its
  `Exports` describes emitted names, fields and constructors in declaration
  order. The source-only API need not collect metadata. SMT still translates
  the actual Go sources including wrappers.
* `internal/driver` owns private module creation, foreign checks, writing
  packages, compilation and lossless report transport. `New() (*Module,error)`
  prepares a verification module with engines and `Dir`; defer `Close()`.
  `CheckForeign(*types.Program) error`, `WritePackage(slot string, files
  map[string][]byte) error`, `Build(context.Context, source string) error`,
  and `Run(context.Context, timeout time.Duration, stdin []byte, args ...string)
  (verify.Report,error)` keep compilation outside each execution timeout.
* `internal/verification` owns typed compare/explore requests, staging,
  engine selection and replay. A revision run shares a session, not a binary
  or result, between functions. The CLI handles flags, diagnostics and files.
* Freshness groups work by policy. Generated claims cannot become lemmas for
  sibling claims. Compile the original policy once on demand for all witness
  searches and replays; keep independent budgets, exact World decoding and
  separate results per signed obligation. Release resources after both versions.

## Consequences

No persistent caches or solver dependency for ordinary proofs. Retain the
original package and generated source as independent oracles. Exercise solver
failure, non-reproduction, mixed obligations, build selection, private fields,
constructor order, export collisions and replay against the public commands.
