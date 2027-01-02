# CLI reference

[日本語](cli.ja.md)

| Command | Purpose |
| --- | --- |
| `go4t check [--full-types] [--trace-rewrites[=LAW]] FILE.gt\|DIR...` | Load, type-check and verify laws/proofs; warnings do not fail; foreign ABI is not checked here. |
| `go4t synth FILE.gt [--plan auto] [-o FILE.gt]` | [Derive a finite function from its laws](#synthesize-a-decision) and check its proof. |
| `go4t synth FILE.gt --interactive [--answer State,Event=Next]... [--json] [-o NEW_DIR]` | [Resolve an incomplete history model](#resolve-an-incomplete-history-model) by choosing among satisfying transitions. |
| `go4t synth --incremental [--json] [-o NEW_DIR] FILE.gt...` | [Recheck successive history revisions](#recheck-successive-history-revisions) in one process. |
| `go4t synth FILE.gt --bundle NEW_DIR [--depth N]` | [Publish a checked scalar implementation](#publish-and-recheck-a-scalar-bundle) and its evidence. |
| `go4t synth FILE.gt --check-bundle DIR` | Check a saved scalar implementation against the original input without searching again. |
| `go4t synth FILE.gt [--plan auto] --against DIR --func NAME [--domain FILE.json] --emit-go NEW_DIR` | [Compare a replacement with the original Go function](#keep-the-original-go-signature) before publishing a review bundle. |
| `go4t controller FILE.gt -o DIR` | [Generate an OwnedConfigMap or WebApplication reconciler](#generate-a-controller) for a typed Kubernetes API. |
| `go4t controller FILE.gt --machine-binding BINDING.json -o NEW_DIR` | [Derive a history operator](#derive-a-history-operator) and its CRD in the current Go module. |
| `go4t diff --before OLD.gt --after NEW.gt [--json]` | [Compare history machines](#compare-history-machines) and find a shortest distinguishing history. |
| `go4t diff --before OLD.gt --after NEW.gt --before-binding OLD.json --after-binding NEW.json` | [Check API and saved histories](#check-api-and-saved-histories) for an upgrade or rollback. |
| `go4t observe DIR [--timeout DURATION]` | [Check exact deletions across existing fake-client tests](#observe-and-amplify-go-tests) (experimental). |
| `go4t amplify DIR --plan FILE [--timeout DURATION]` | [Exercise variations of a Go test](#observe-and-amplify-go-tests) (experimental). |
| `go4t extract DIR --func NAME [-o NEW_FILE.gt]` | Extract a pure Go function and its local helpers. |
| `go4t verify --against DIR FILE.gt\|DIR` | Compare executable return values on a finite domain or validate scalar Go via Z3. |
| `go4t explore FILE.gt\|DIR --invariant NAME` | Check reachable states, reporting a shortest violating event path. |
| `go4t linearize MODEL --history FILE` | [Check recorded calls](#check-recorded-calls) against a sequential specification. |
| `go4t shrink MODEL --witness FILE` | [Reduce a counterexample](#reduce-a-counterexample) and confirm the violation. |
| `go4t mutate FILE.gt --plan FILE` | [Test the requirements](#test-the-requirements) on deliberate variants. |
| `go4t abstract MODEL --preserve-progress NAME` | [Build a checked quotient](#build-a-checked-quotient) of a deterministic finite model. |
| `go4t explore FILE.gt\|DIR --progress NAME` | [Check eventual completion](#check-eventual-completion) and replay a fair infinite counterexample. |
| `go4t explore FILE.gt\|DIR --conformance NAME --emit-traces NEW_DIR` | [Generate a transition cover](#compare-model-traces-with-go) for a Go test adapter. |
| `go4t prove FILE.gt\|DIR [--composition NAME] [--invariant NAME] [--strengthen auto] [--emit-proof NEW_DIR]` | [Prove inductive safety](#prove-inductive-safety) and emit ordinary, independently checkable laws. |
| `go4t prove MODEL --engine cegar` | [Find a safety proof](#find-a-safety-proof-without-enumerating-detail-states) by refining a predicate abstraction. |
| `go4t discover MODEL` | [Find and check mathematical laws](#discover-laws-of-a-transition-system) without a target predicate. |
| `go4t freshness POLICY.gt [--go DIR --func NAME]` | Check whether an observed fact still holds after interfering calls. |
| `go4t build [--full-types] [-o FILE] FILE.gt\|DIR...` | Build an executable; retain generated Go sources beside the input. |
| `go4t build [--full-types] --emit-go DIR [--package NAME] FILE.gt\|DIR...` | Emit Go sources only; package defaults to `main`. Other package names produce typed exports (§8.7). |
| `go4t run [--full-types] FILE.gt\|DIR... [-- args...]` | Build and execute; inherits stdin; preserves exit status. |
| `go4t test FILE.gt\|DIR...` | Run zero-arg `testName` functions returning `Bool` or `IO[Bool]`. |
| `go4t test MODEL --property NAME` | [Generate inputs and replay failures](#generate-and-replay-inputs) for a named predicate. |
| `go4t test MODEL --campaign NAME` | [Collect counterexamples](#collect-counterexamples) across independent checks, with optional feedback. |
| `go4t explore MODEL --history NAME` | [Check history](#check-history) before each transition and identify indistinguishable paths. |
| `go4t simulate MODEL --scenario NAME` | [Run a virtual schedule](#replay-a-schedule) and record its decisions. |
| `go4t explore MODEL --reach NAME` | [Check activation](#check-activation) and reachability on a finite graph. |
| `go4t eval 'EXPR' [FILE.gt\|DIR...]` | Evaluate a pure value or IO result; imports come from the first file. |
| `go4t bind IMPORT [FILE.gt\|DIR...] [-o FILE.gt\|DIR] [--prefix STR] [--shim DIR]` | Generate declarations and optional Go shims for inspection or legacy use. |
| `go4t fmt [-w\|-d\|-l] FILE...\|DIR` | Canonical formatting; `-l` exits 1 on differences. |
| `go4t init <module-path>` / `go4t get <path>@<version>` | Project and dependency management. |
| `go4t lsp` | Stdio language server (diagnostics, hover, definition, symbols). |

`go4t check --trace-rewrites=compileContext stack.gt` prints the goal on
stderr after each explicit `rewrite` in `compileContext`. Use `--trace-rewrites`
without a name to see all laws. `LHS`, `RHS` or `both` identifies the side
that changed; `unchanged` also shows the instantiated pattern to look for.
The filter only affects tracing. The checker still checks the whole package
and reports failures even after a successful rewrite.

`check`, `synth`, `prove` and `controller` verify proofs; `freshness` also uses the law checker for its policy.
`build`, `run`, `test` and `eval` omit laws/proofs
from generated code but still require their source to parse and type-check.

`go4t build` writes the executable in the current directory, named after the
first input directory or the first input file without `.gt`. `-o FILE` selects
another executable path; an existing directory is rejected. Generated sources
remain in `DIR/_gen` for a directory input or `FILE_gen` for a file input.
`--emit-go DIR` selects source-only output and cannot be combined with `-o`.
`--package NAME` is available only with `--emit-go`.
`check` and non-`main` library packages do not require an entry point. If
declared, `main` must have type `func main() IO[Unit]`; a library exposes
it as `Main() rt.IO`. `run`, executable builds, and `--emit-go` with the
default package `main` require this entry point.
For example, running a library without one reports
`run: an executable needs func main() IO[Unit]; use build --emit-go DIR --package NAME for a library without main`.

Building requires Go on PATH. The compiler reuses a Go module that provides
`go4t`, or supplies its embedded runtime in a temporary module without changing
the user's `go.mod`. Go build diagnostics are printed on stderr and failures
exit nonzero.
Temporary binaries for `run`, `test` and `eval` disable Go's VCS stamping
(`-buildvcs=false`); `build` retains Go's default stamping for shipped binaries.

`go4t get <path>@<version>` runs `go get` and records the selected version in
`go4t.mod`; it does not generate bindings. Use `import "go:<path>"` to bind Go
packages on demand while loading the program.

Exit codes: ordinary IO errors 1, uncaught action panic 2. Recover inside the
program with `io.tryIO(action) : IO[Result[io.IoError, A]]`. With
`GO4T_TRACE=1` an uncaught panic also prints the Go stack, which locates the
shim or binding that raised it.

`go:` imports cache generated bindings and Go shims under
`os.UserCacheDir()/go4t/bind/<key>/` (`bindings.gt` and `shim.go`). Set
`GO4T_CACHE=/path/to/cache` to use `/path/to/cache/bind/`, or `GO4T_CACHE=off`
to regenerate on every invocation. Keys include the go4t binary identity, Go
version, package export-data content, direct imports' export-data hashes sorted
by import path, binding options, and shim import path. Changing a direct import
invalidates the binding; editing or touching a user `.gt` file does not.
Checking and building can have separate entries because their shim import paths
differ. Missing or unparsable entries are regenerated, and cache write failures
do not prevent compilation. `GO4T_TRACE=1` reports per-package cache hits,
misses, disabled caching, and cache errors on stderr.

## Observe and amplify Go tests

These experimental commands execute **trusted local code**, including package
initializers and test helpers. A plan contains executable Go. Use repeatable,
disposable tests without access to live services, credentials or important
data. A private test overlay is not a sandbox. Run from a checkout with the
target toolchain and dependencies already available (the commands disable
module downloads, clear `GOFLAGS` and use `-mod=readonly`). The example
needs the separate `controller` module's Go version.

```sh
cd controller
go mod download
go4t observe ./testdata/observe
go4t amplify ./testdata/observe --plan testdata/observe/changes.amp
```

`observe` needs no annotations or plan. It looks for direct
`fake.NewClientBuilder()…Build()` calls in internal tests and evidence of
both UID and resourceVersion checks. It runs selected tests repeatedly,
omitting one deletion precondition at a time. If both changes trigger the
same existing guard, it tests the hypothesis that other exercised deletes
from the same call site and concrete type require both matching values.
The calibration test itself does not establish propagation. There must
be an observation in a different test. The current profile recognizes
a top-level test with an `if` disjunction checking each captured pointer
for nil and comparing its dereferenced value with `!=`, then one
`t.Fatal` or `t.Fatalf`. It supports named pointer objects and either a
single `client.Preconditions` value or no delete options. It does not
execute arbitrary option methods a second time. Calibration stops after
32 test invocations; the report distinguishes `limited`, `anchors`,
`unknown`, `excluded`, `skipped`, `matched` and `violations`. A match
does not imply every deletion or test was instrumented.
The reference is the object passed to `Delete`, **not** a live server read.
This cannot certify ownership, an unexercised branch, or a legitimate
exception to the hypothesis. Unsupported calls and absent evidence are
not matches. Recalibrate on every build; never transfer a result by line
number to another revision.

`amplify` uses the [plan](../controller/testdata/observe/changes.amp) and
[original test](../controller/testdata/observe/cleanup_test.go). `source`
selects a test, `cut` identifies the first assignment to replace and `invoke`
selects the action to repeat. `client` identifies the fake client. `track`
names a helper, its interceptor variable and a concrete pointer type;
`watch` names the target and peer. Each `case NAME preserve|withdraw` runs
the setup prefix afresh, applies the following trusted Go statements
(`update NAME` writes a fixture change), and repeats the action.
The plan supplies the expected outcome, never a recording of the result.
Check the actual target and peer after the action. Retention requires the
same target and no deletion; withdrawal requires absence and one deletion.
Use synchronous clients and a deterministic prefix with `ctx` and two
named object pointers in scope. The named action statement must be the
same on both sides of the unique cut assignment. The harness must declare
the interceptor with `:=`. When deleting, pass one `client.Preconditions`
value containing the live UID and resourceVersion. Other option forms
are not evaluated by the instrument. Generated cases supplement, not
replace, ordinary tests.

Both commands report JSON. `TESTED` (exit 0) means only the observed checks
matched. `VIOLATION`, `TEST_FAILED` and `UNKNOWN` exit 1. Inspect the
evidence before acting on a finding. A malformed plan, build failure or
timeout is an error, not a counterexample. `--timeout` bounds the whole
command (default `2m`); test output is limited to 8 MiB per invocation.
See [ADR 0073](adr/0073-test-observation.md).

## Edit an unresolved specification

`go4t fmt` and the language server recognize [scalar synthesis requests](../SPEC.md#editing-scalar-synthesis-requests).
The editor checks each request as its own file, even beside another request
for the same name. It can report type errors without an implementation or a
solver. An empty diagnostic list does not establish that a solution exists.
Keep requests separate from ordinary library sources: `check DIR` rejects
unresolved input rather than silently skipping files.

## Publish and recheck a scalar bundle

Put Z3 on `PATH` (tested with 4.13.4). Save this as `maximum.gt`:

```text
package extrema

synth func maximum(a Int, b Int) Int

law commutative(a Int, b Int) { maximum(a, b) == maximum(b, a) }
law upperBound(a Int, b Int) { maximum(a, b) >= a }
law selective(a Int, b Int) { (maximum(a, b) == a) || (maximum(a, b) == b) }
```

```sh
go4t synth maximum.gt --bundle out/max &&
go4t synth maximum.gt --check-bundle out/max &&
go4t check out/max/source &&
go4t build --emit-go gen/extrema --package extrema out/max/source
```

`--bundle` requires a new directory. Success reports `SYNTHESIZED` on stderr,
not a program on stdout. Stop on nonzero exit. `--depth` sets the maximum
number of nested decisions (0–3, default 3); depth 0 cannot express this
maximum. `BOUNDED` is not a contradiction. Neither bundle option combines
with `-o`, `--plan`, `--against` or its options.

| File | What it establishes |
|---|---|
| `source/maximum.gt` | Ordinary function, laws and proofs; use **this subdirectory** with `check` and `build`. |
| `maximum.ir.json` | Expression IR v2, checked against that exact selected behavior. |
| `derived.spec.gt` | Equivalent definition, including the second bound inferred from symmetry. Omitted if no equivalent pointwise definition was obtained. Not a copy of independent requirements. |
| `evidence.smt2` | Numbered refutations. Recheck compares this file with reconstructed queries; never run an untrusted script directly. |
| `report.json` | `profile: scalar`, version 2, input and artifact digests, selection, limits, requirements, checks and producer metadata. |

Copy the whole directory and the unchanged input to another machine or Go
module. `--check-bundle` takes no depth override. It returns `RECHECKED`
JSON on stdout with the checker identity and saved report digest, without
writing to the bundle. Save the receipt **outside** the directory. Wrong
input bytes (including whitespace), missing or extra files, changed claims,
unsupported versions and failed proofs are errors. Regenerate old experimental
reports from the original input; do not edit a version number to upgrade them.

`check source/` alone cannot tell whether an entire law was removed.
Rechecking also verifies agreement with the original definition. For
`synth any func`, keep trusted source and IR digests separately if the
previous choice itself matters: a fully replaced, independently valid bundle
is not authenticated by its own report. The checks do not certify a Go compiler.

## Synthesize a decision

Save as `gate.gt`. The two rules overlap when neither flag is set. They agree,
so their order does not matter.

```text
package gate
synth func allow(ready Bool, approved Bool) Bool
law notReady(a Bool) { allow(false, a) == false }
law notApproved(r Bool) { allow(r, false) == false }
law proceed() { allow(true, true) == true }
```

```sh
go4t synth gate.gt -o generated/gate.gt
go4t check generated/gate.gt
go4t build --emit-go core --package gate generated/gate.gt
```

The output is ordinary go4t, including the original laws and checked proofs.
Without `-o`, stdout contains only that source. Success (`SYNTHESIZED`) and
diagnostics go to stderr. Use a separate file: `-o` atomically replaces the
destination on success. Stop on nonzero exit; an older output may still exist.

Remove `proceed` and `UNDERSPECIFIED` identifies the input where either answer
works. Require `allow(false, true) == true` instead and `CONFLICT` identifies
incompatible rules. `UNSUPPORTED` means the input is outside the fragment;
`UNKNOWN` includes exhausted limits and failed proofs, not evidence of conflict.

Use one signature per file, with `Bool` or local enums without payloads.
Each law must equate one direct target call to a literal, constructor or
parameter. Arguments use the same forms. Guards may conjoin Boolean parameters
or their negations. No imports, sampled proofs or calls inside calls.
See [ADR 0037](adr/0037-finite-law-synthesis.md) for limits and proof scope.

For several independent facts, a single **flat record** keeps the fields
named even when their types are identical:

```text
package gate
type Facts = { enabled: Bool, approved: Bool }
synth func allow(f Facts) Bool
law disabled(o Facts) requires !o.enabled { allow(o) == false }
law active(o Facts) requires o.enabled { allow(o) == o.approved }
```

The exported Go API remains `Allow(f Facts) bool`. Record laws pass the
entire binder to the target and may use a direct field as the result.
Fields can be Boolean or local nullary enums; guards can only conjoin signed
Boolean fields. Guards restrict a law, not the input domain. Removing `active`
leaves two inputs unspecified. See [ADR 0040](adr/0040-finite-record-synthesis.md).

### Group related laws

A `rules` block shares the binder and target. Each enclosing `when` contributes
one more precondition to every row inside it. For example, replace the two laws
in the record example above with:

```text
rules allow(o Facts) {
  disabled: !o.enabled => false
  when o.enabled {
    pending: !o.approved => false
    accepted: o.approved => true
  }
}
```

These are equations, **not ordered branches**. Two matching rows must agree.
No catch-all is inserted. The checked output contains ordinary named laws,
so an explicit proof can refer to a row by name. Use `synth` on the input
and `check` on its output. See [ADR 0042](adr/0042-grouped-laws-and-lifecycle.md).

### Plan a decision and check independent requirements

`--plan auto` and `invariant` are independent options for a single nonempty
flat record of Boolean fields. The result is a Bool or a nullary enum.
[Run the access example and make it fail](law-first.md#check-a-requirement-without-defining-the-answer).

- `--plan auto` compares a flat decision with an optional split through one
  Boolean result. It may keep the flat form. It cannot be combined with
  explicit `stage` or `from` wiring. `fact` and `yield` still apply.
- `invariant` uses the [law syntax](laws.md#what-a-law-is) in a synthesis
  input. Use a result equation, a Boolean call or its negation, or an
  exhaustive Boolean-valued `match` on an enum result. Join Boolean fields
  or their negations with `&&` in guards. A local guard function can name
  such a conjunction. Run `check` on the **output**, where each invariant is
  an ordinary law.

To check a permission relation or several decisions together, append these
declarations to the [access policy](../cmd/go4t/testdata/access/policy.gt):

```text
func permitted(o Seen, a Action) Bool {
  match a {
    Withdraw => o.revoked || o.fault || o.replaced
    Publish => o.ready && !o.revoked && !o.fault && !o.replaced
    Preserve => o.connected && !o.ready
    Wait => !o.connected && !o.ready
  }
}
func healthy(o Seen) Bool { !o.revoked && !o.fault && !o.replaced }
invariant allowed(o Seen) { permitted(o, decide(o)) }
invariant recovery(o Seen) requires healthy(o) {
  (decide(o{ready: false, connected: true}),
   decide(o{ready: false, connected: false}),
   decide(o{ready: true})) == (Preserve, Wait, Publish)
}
```

The first claim checks the chosen action, not every possible action. Each
call in the second starts from the same `o`. This checks the three decisions
under stated conditions, not whether recovery eventually occurs.

Plain `synth` writes source to stdout unless `-o` is given. The JSON
summary, when present, goes to stderr alongside human diagnostics. With
`--against`, read the JSON report on stdout, also saved as `evidence.json`
on success. Use `stages[].plan` instead of `plan` in that report.

| Field | How to read it |
| --- | --- |
| `plan.shape`, `plan.cut`, `plan.rest` | `flat` or `cut`; for a cut, the fields used before and after the Boolean split. |
| `plan.unused` | Fields omitted from the decision, not from the signature or comparison domain. |
| `plan.table_sizes`, `plan.validated` | Internal table sizes versus the number of original inputs checked. Do not add the table sizes to infer coverage. |
| `obligations[]` | Claim name, proof origin, number of satisfying inputs (`premises`), representative cases inspected for diagnostics (`examined`) and status. A confirmed violation includes `input`, `expected` and `actual`. |

The full table must fit **before** planning: at most 16,384 inputs and
65,536 defining assignments before guard filtering. Invariants have their
own 65,536-assignment budget **after** guard filtering and **before**
projection. Pinning one of twelve flags costs 2,048 assignments, even
when the residual decision is constant. `--limit` controls raw Go comparisons, not
these budgets. An `obligations` counterexample refutes a requirement;
a `raw` counterexample shows a difference between Go functions. An
inconclusive proof is neither. See the [finite synthesis specification](../SPEC.md#finite-synthesis-inputs).

## Keep the original Go signature

Use this mode when replacing a pure package-level Go decision with one
argument and one result. It keeps private types and fields in their owning
package. The generated Go has no go4t runtime dependency. Run only on
trusted code: the comparison builds and runs Go in the target module,
including package initialization. Supply dependencies locally; this is
not a sandbox. Keep credentials and production inputs out of the trial.

From the repository root with a freshly built `go4t`:

```sh
fixture=cmd/go4t/testdata/retirement
out=$(mktemp -d)
./go4t synth "$fixture/retirement.gt" --against "$fixture" --func decide \
  --domain "$fixture/domain.json" --emit-go "$out/review"
./go4t check "$out/review/stage0.gt"
./go4t check "$out/review/stage1.gt"
```

The [Go reference](../cmd/go4t/testdata/retirement/decision.go) accepts an
unexported `snapshot` and returns a `plan`. The [entry rules](../cmd/go4t/testdata/retirement/retirement.gt)
read a Bool from [a second stage](../cmd/go4t/testdata/retirement/eligibility.gt).
Each stage has a flat Bool record and returns Bool or a nullary enum.

* `//go4t:fact next.sameHead = x.previous == x.revision` names the projection.
  `x` always means the raw argument. Exact same-name Boolean fields are
  implicit. Use direct fields, constants, literals, equality, inequality,
  negation and Boolean conjunction or disjunction. No calls or conversions.
* `//go4t:stage eligible eligibility.gt` loads one local file below the entry
  directory. `//go4t:from next.keep = eligible.keep` connects its Boolean
  result to one entry field. Bind upstream fields using the alias `eligible`.
* `//go4t:yield Rearm = plan{action: rearm}` maps a result by name, never by
  enum position. Specify every field of the original result, including zero
  values. Copy a dynamic reason directly from `x.failure`. A direct Bool
  answer needs no mapping. See [the single-stage example](adr/0041-native-go-synthesis.md#interface).

Use the invoking module for `--against`. The [JSON domain](../cmd/go4t/testdata/retirement/domain.json)
gives an array per open input (`x` for a scalar, `x.field` for a record).
Include every string or integer field, even an unused one. Boolean axes always
include both values. Include compared literals and another value, and cover
both equal and unequal field pairs. Compared revision strings need `""` and
two distinct nonempty values. Defaults: `--limit 1000000` raw cases and
`--timeout 30s` for comparison. Do not combine native mode with `-o`.

On success, stdout and `evidence.json` contain the same report. Inspect
`stages[].core` (all finite rows), `stages[].uncovered` (rows not reached by
the raw domain) and `raw` (the entire original Go return value). The fixture
checks 4 and 512 stage rows, then 1,152 raw inputs. `EXHAUSTIVE` is relative
to those domains, not a proof about arbitrary strings. A `COUNTEREXAMPLE`
can follow successful law checking. [Try changing a single rule](law-first.md#catch-a-wrong-law).
Any failure stops publication.

`--emit-go` must name a new directory. Review `candidate.go`, the numbered
checked stages and their digests. The candidate **replaces** the function;
do not compile two definitions together. Test the replacement with the
unchanged callers before adopting it. The command does not edit the target.

## Prove inductive safety

Use `prove` when you want a proof for any number of steps of a fixed model.
A closed `explore` graph also covers arbitrary run lengths. The difference
is that a direct induction proof need not enumerate the reachable graph.

```sh
model=cmd/go4t/testdata/induction/delivery.gt
out=$(mktemp -d)
go4t prove "$model" --strengthen auto --emit-proof "$out/proof"
go4t check "$out/proof"
go4t test "$model"
```

The [delivery example](../cmd/go4t/testdata/induction/delivery.gt) forbids
a visible value after the receiver closes. A pending write can still arrive.
The missing fact is **a pending write at a closed receiver has already been
invalidated**. `--strengthen auto` tries implications between two fields, or
two fields together implying a third. `--candidate NAME` (repeatable)
instead supplies your own public `State → Bool` predicates; both options
can be combined. Neither lets you assume an unproved fact.

Run `go4t prove "$model"` without hints. Expect exit 1 and `UNKNOWN` with
`NOT_INDUCTIVE`: a closed receiver with a pending, valid write and nothing
visible would violate safety on arrival. That state is unreachable here.
`induction` shows one transition, **not an execution trace**. Compare with
the separate `reachability` verdict. To see a real failure, change only
`invalidated: s.pending` to `invalidated: false` in a temporary copy. The
shortest counterexample is `Send, Fence, Arrive`. Only confirmed violations
carry top-level `events`. For application replay obtain separate contracted
`explore` reports; `prove` does not accept receipts or create them.

Use a flat Bool record `State`, nullary enum `Event`, public `initial`,
`step` and `safe` (or `--invariant NAME`) in one import-free package. Pass
one file or a directory of `.gt` files. Keep the output directory new and
outside an input directory. `evidence.json` records the original subject,
ordered events, retained and rejected candidates, proof work and source
digests. A proof checks the base, preservation over **all** events and the
implication to the requested predicate. Only `PROVED` exits zero. An unsafe
initial state has the empty trace `[]`.

The diagnostic budgets are `--pairs 1000000` across selection rounds,
`--states 100000` for reachability and `--timeout 30s` for execution,
excluding compilation. At most 256 helpers are considered. `BOUNDED` and
`UNSUPPORTED` do not establish safety. The [proof contract](adr/0047-inductive-invariant-verification.md)
covers neither eventual progress nor arbitrarily many participants.

### Discover laws of a transition system

The [request counter](../examples/discovery/requests.gt) supplies only `initial`
and `step`. No `safe`, expected equation or external solver is needed.

```sh
model=examples/discovery/requests.gt
out=$(mktemp -d)
go4t discover "$model" --family conservation --emit-proof "$out/proof" --emit-discovery "$out/search" > "$out/report.json"
go4t check "$out/proof"
go4t discover "$model" --check "$out/proof"
go4t discover "$model" --baseline "$out/proof"
```

`findings[].formula` explains `issued == pending + completed + cancelled`.
The arithmetic is wrapping signed Int; this proves neither sufficient inventory
nor absence of overflow. `check` checks ordinary laws. `discover --check` also
binds the supplied proof to the chosen source, tool, permissions and exact
claims, without running discovery. Keep the proof directory unchanged. Both
output directories must be new and separate. Search diagnostics are optional,
not evidence. A run with no proven laws emits no proof package.

The input profile is the isolated flat package used by `prove --engine cegar`
below, minus its target. Include at least one Int field. `--allowed NAME`
restricts transitions, not initial states. `--family all` is the default:

- `conservation` checks an initial level and all-state preservation.
- `affine` tests level invariance under copies, offsets and resets.
- `guarded` searches conjunctions of Bool and enum literals. Check entry
  and preservation separately; require a reachable active witness in
  generated Go. See the [recovery model](../cmd/go4t/testdata/discovery/allocation/model.gt).
- `modular` searches conserved multiples of single changing counters.
- `balance` checks signed per-event changes, not a constant level.
  Balance and modular searches require constant increments. With
  `--find-exceptions`, a replayed exception is a hypothesis, not a bug.

`--baseline DIR` checks old evidence, then transports each fixed law, including
its original level, by field and event name. Reordering is allowed; renames,
changed domains or permissions can be `INCOMPARABLE`. `LOST` requires a
replayed first violating prefix (`[]` at entry). A newly proved law is `NEW`
only with a violation on the old model. A discovery miss is not a loss.
`--suggest-repairs` with a baseline proposes single ±1 edits to constant
increments. It never edits code or decides which repair is intended.

For CI, **review** the report's `selection` object and commit it separately as
JSON. Keep the complete ordered schema, including enum ordinals; terms refer
to zero-based field positions. Preserve signed 64-bit integers exactly. Use
`go4t discover MODEL --require accepted-laws.json`. An empty selection fails.
Do not regenerate the requirements from the version being checked.

Exit zero means a completed search (`DISCOVERED` or `NO_LAWS_FOUND`), a
successful `--check`/`--require` (`PROVED`), or `PRESERVED` for the baseline.
Search is incomplete. `UNKNOWN`, `BOUNDED` and `UNSUPPORTED` are not proofs.
Defaults: `--candidate-limit 4096 --proof-limit 256 --guard-limit 256
--max-terms 6 --coefficient-bound 3 --replay-steps 100000 --timeout 30s`.
Term and coefficient limits bound enumeration, not exact elimination.
Evidence is independent of the diagnostic samples, rankings and search costs.

### Find a safety proof without enumerating detail states

The [reservation model](../cmd/go4t/testdata/symbolic/reservation/model.gt)
reserves the next generation. `Advance` cancels the reservation. Delivery
increments the generation without testing the reserved number. The safety
condition is not inductive by itself: an unreachable pending request for
the wrong number could still be delivered.

```sh
model=cmd/go4t/testdata/symbolic/reservation/model.gt
out=$(mktemp -d)
go4t prove "$model" --engine cegar --invariant safe --emit-proof "$out/proof" --emit-discovery "$out/search"
go4t check "$out/proof"
go4t prove "$model" --engine cegar --invariant safe --check "$out/proof"
```

The first command tries the property directly. If necessary it uses
counterexample-guided abstraction refinement (CEGAR) to discover a
stronger region. `check` replays the ordinary laws. `prove --check` also
binds them to the original files, tool, target and any `--allowed NAME`
restriction. Keep the proof directory unchanged. The optional discovery
directory is separate: it describes the candidate graph and traces,
predicates, refinement history, region and work. It is not evidence of
safety and is unnecessary for rechecking.

Use one isolated, import-free package with a flat `State` record of Bool,
wrapping Int or nullary enums, a nullary `Event` enum, pure nonrecursive
`initial() State`, `step(State, Event) State` and `safe(State) Bool`.
Use `--invariant NAME` to select a different property. `--allowed NAME`
restricts the claim to transitions admitted by a `(State, Event) Bool`
function. `--predicate NAME` (repeatable) suggests a Boolean distinction;
its truth is never assumed. Do not combine this engine with `--pairs`,
`--strengthen`, `--candidate`, `--composition` or `--population`.

`--backend native` is the default. `--backend hybrid` requires `z3` on PATH
for discovery; it cannot turn an unanswered query into an impossible edge.
Neither backend uses a solver to certify the generated induction proof.
`--require-simulation` adds a separate gate: verify the selected relation
covers all permitted successors on its closed safe region. Only a checked
simulation can be reused as such. A direct proof does not certify the
relation, temporal properties, external systems or an implementation.

`PROVED` requires checked base, preservation and consequence. A top-level
`COUNTEREXAMPLE` contains the first violating prefix of the replayed word
(`[]` at start), not necessarily a shortest concrete counterexample. A
spurious path or failed proof is never a counterexample. `UNKNOWN` means
the search did not establish the claim, `BOUNDED` a resource cutoff, and
`UNSUPPORTED` an input outside this profile. Only `PROVED` exits zero.
An additional failed simulation gate keeps the proof result separate.

Default ceilings across the run: `--states 100000 --edges 2000000
--predicates-limit 16 --candidate-limit 4096 --refinements 32
--replay-steps 100000 --smt-queries 2048 --proof-limit 256 --timeout 30s`.
At most 64 active predicates including the violation bit. Optional simulation
checking is limited to 1,024 block/event rows and 1 MiB of generated source.
An `auto` or `sample` proof in the input is outside the solver-free profile.
Programs can take
more time to prove than to explore. See [ADR 0053](adr/0053-symbolic-abstraction-and-cegar.md).

### Compose guarantees on one model

```sh
models=cmd/go4t/testdata/composition
out=$(mktemp -d)
go4t prove "$models/grant.gt" --composition Lifecycle --emit-proof "$out/grant"
go4t check "$out/grant"
go4t test "$models/grant.gt"
go4t prove "$models/delivery.gt" --composition Delivery --strengthen auto
```

In [grant.gt](../cmd/go4t/testdata/composition/grant.gt), `Source` promises
that completion has evidence; `Grant` uses `//go4t:assume sourceSafe`. This
is a proof obligation for the named provider, not an axiom. `//go4t:effect
safeStep` checks the **opening edge**, not that evidence lasts forever after
opening. Try replacing `s.cachedDone && s.done` with `s.cachedDone` in a copy:
`ConfirmCleanup Recheck Observe LoseEvidence Regrant` opens on stale evidence.
`composition.trace.failed` names the violated requirement. An edge-only
failure need not violate the state predicate checked by `explore`.

Declare one named plan, with one owner per state field and event. Each
component names its guarantees; see the [directive example and rules](adr/0048-compositional-verification.md#user-contract).
Every event must preserve every region, including peers' regions. Even a
safe foreign change fails the unconditional frame check. `--strengthen auto`
uses owned fields plus optional `//go4t:reads` for candidate generation only;
`--candidate` supplies shared helpers. Neither restricts transitions.
Omitting `--composition` asks only the ordinary induction question.
A successful safety proof does not establish progress: run the positive
examples separately.

## Build a checked quotient

Choose what future inputs must distinguish. The Finalizer already declares
a response property, so no new model source is needed:

```sh
out=$(mktemp -d)
go4t abstract controller/finalizer/model --preserve-progress Cleanup --emit-model "$out/review"
go4t abstract controller/finalizer/model --preserve-progress Cleanup --check "$out/review"
go4t explore controller/finalizer/model --progress Cleanup --using-abstraction "$out/review" --fairness declared
```

The first command enumerates 748 states and 11,220 allowed edges. Its
32 classes and 480 edges preserve Cleanup, **not** every field, safety
predicate or implementation checkpoint. An omitted input differs from a
silent loop. A failed safety predicate remains false: a checked quotient
is not a safety verdict. Without `--emit-model`, just print the JSON report.
Add `--check-safety` to require every preserved invariant to hold; a
violation then yields a separate `safety` counterexample and nonzero exit
without erasing successful correspondence or minimality.

Combine `--preserve-invariant safe` (repeatable), `--preserve-conformance
Cleanup` and `--preserve-progress Cleanup` to retain additional information.
Conformance preserves ordered reads, effects and the same declared call
ceiling, not measured cost. Alternatively select `--plan FullCleanup` with
standalone comments in the entry file:

```text
//go4t:abstraction FullCleanup
//go4t:preserve-invariant safe
//go4t:preserve-conformance Cleanup
//go4t:preserve-progress Cleanup
```

Use `--predicates auto` for field relevance and behavioral test explanations.
A named plan can add `//go4t:predicate NAME` for a Boolean state function
or `//go4t:explain Patch TryPatch RejectPatch` for an event and two declared
marks. Observing a rejection alone cannot identify the attempt guard.
Explanations are scoped to reachable states and the candidate vocabulary;
no comparable pair is not evidence of irrelevance. Do not put sensitive
information in model observations, event names or diagnostic fields.

`--check` repeats the same selection and limits against the original source.
A new review contains `quotient.json`, `certificate.json`, `explanations.json`,
`model/abstract.gt` and `evidence.json`. With `--emit-projection`, an additional
`projection.gt` maps reachable detail BFS IDs to class IDs (at most 4,096
rows, `-1` for an unknown ID); it never serializes raw model states.
Preserve the reported `evidence_sha256`
separately; supply it with `--pin` on recheck or `--abstraction-pin` on a
progress search. The source check compares freshly generated, recompiled
output. Never run untrusted files from a review directory. The explicit
progress path checks correspondence and the distinguishing DAG, lifts loops
(including any transient prefix), and replays concrete violations. Replay
that report with ordinary `--progress NAME --replay FILE` on the original.

State, edge, depth and time bounds apply to the detailed model. Defaults:
`--states 100000 --edges 2000000 --depth -1 --timeout 30s`.
`--certificate-limit 20000000` bounds certificate work, `--predicate-limit
4096` bounds diagnostic candidates and `--lift-steps 2000000` bounds loop
restoration. A cut graph is never published. Opt in for repeated checks;
enumeration and correspondence can cost more than a single direct search.
See [ADR 0052](adr/0052-checked-behavioral-abstraction.md) for scope.

## Resolve an incomplete history model

What should `Revoke` do **after** publication? The [open model](../controller/example/policies/publication-open/requirements.gt)
leaves this one transition undecided. From the repository root, run the
following in a terminal and enter a listed state name or its number:

```sh
go run ./cmd/go4t synth controller/example/policies/publication-open/requirements.gt --interactive
```

The prompt on stderr lists `Waiting`, `Approved` and `Live`, each leaving one
complete table. There is no default. Without `-o`, stdout contains the refined
requirements. Only trusted inputs should be used: the model is compiled and
executed. This is not a scalar or native synthesis option.

For a script, `--interactive --json` returns the next question without
reading stdin. A pending question exits 1 with `outcome: UNDERSPECIFIED`;
other errors have no successful transcript. Repeat `--answer` in order,
using the exact row and destination. For example, keep publication irreversible:

```sh
p=controller/example/policies
out=$(mktemp -d)
go run ./cmd/go4t synth "$p/publication-open/requirements.gt" --interactive --json \
  --answer Live,Revoke=Live -o "$out/choice"
go run ./cmd/go4t check "$out/choice/source"
go run ./cmd/go4t diff --before "$p/publication-revoke/requirements.gt" --after "$out/choice/requirements.gt" \
  --before-binding "$p/publication-revoke/binding.json" --after-binding "$p/publication-revoke/binding.json"
```

Review the appended `//go4t:transition Live Revoke Live` in `requirements.gt`.
The input is untouched. `report.json` records the original search counts,
questions, choices, remaining counts and input digests; `machine.ir.json`
and `source/machine.gt` contain the checked result. Keep the refined requirements
for `diff` and `controller`; `check` alone does not validate transition directives.
Use `--before-objects` with `diff` to inspect stored histories. Selecting `Waiting`
instead gives a counterexample on `Approve → Publish → Revoke`. The compiler
asks a question with the smallest worst-case remaining bucket, not necessarily
the shortest possible sequence of questions. A zero bucket is never offered.
No output directory is published on incomplete answers, conflict or cancellation.

## Recheck successive history revisions

Supply trusted, complete files in chronological order, with flags first.
This example resolves an open question, withdraws the answer and changes
it. Run from the repository root:

```sh
p=controller/example/policies/publication-open/requirements.gt
out=$(mktemp -d)
for next in Live Waiting; do
  cp "$p" "$out/$next.gt"
  echo "//go4t:transition Live Revoke $next" >> "$out/$next.gt"
done
go run ./cmd/go4t synth --incremental --json -o "$out/review" \
  "$p" "$out/Live.gt" "$p" "$out/Waiting.gt"
go run ./cmd/go4t check "$out/review/source"
```

Use `go4t synth --incremental --json -` to feed one **path** per line;
wait for a result before editing the same file again. End input to finish.
The first revision checks all 19,683 tables. Subsequent edits here only
change row requirements: all graph classifications can be reused, not
just the previous solution. Changing observations invalidates affected
checks. Changing constructor order, names or the initial state restarts
the full scan. No files or results from a previous process are trusted.

One JSON line per completed revision records `search` (logical counts),
`reuse.rechecked` and `reuse.reused` (candidate graph checks only).
The model is still checked and executed; selected code is freshly proved
and replayed. `UNDERSPECIFIED` includes the next question. An intermediate
`CONFLICT` or question does not stop later edits. Only a final `SYNTHESIZED`
can exit 0 and publish `requirements.gt`, `source/machine.gt`, `machine.ir.json`
and `report.json`. A final unresolved input or an error never publishes
an earlier solution. Use `diff` separately to judge compatibility.

## Compare history machines

Compare two trusted [history requirements](adr/0068-history-machine-synthesis.md)
files. The command compiles and executes both models and checks their unique
implementations. It does not consume a saved IR, require Z3, load a binding or
contact Kubernetes. From this checkout:

```sh
policies=controller/example/policies
go run ./cmd/go4t diff --before "$policies/publication/requirements.gt" --after "$policies/publication-revoke/requirements.gt"
```

The original six transitions are unchanged. `Revoke` adds three rows. All
histories over `Approve` and `Publish` agree, so this exits 0. The old machine
cannot read even a single `Revoke`: rollback is incompatible. Swap the inputs
to check the reverse direction as a gate.

Names, not enum ordinals, identify states and events. The table comparison
includes every row; the behavior check explores reachable **pairs** from
the two initial states, breadth first, using only shared events. A differing
state label produces a shortest witness (alphabetical tie-break, `<initial>`
for zero events). A missing event is already a one-step witness. These are
model-level results: a changed API code or a different side effect is invisible.

`--json` writes one version 1 `history` report: input hashes and search counts,
state/event sets, transition counts and changed rows, `shared` traversal and
`backward`/`rollback` verdicts. An omitted side of a change or witness means
the input is absent there; an empty `events` array means an initial mismatch.
Exit 1 with a report means some old history is no longer supported or gives a
different state. A failed check such as `BOUNDED`, `UNDERSPECIFIED` or
`CONFLICT` exits nonzero with diagnostics on stderr and no comparison on stdout.

### Check API and saved histories

Add both binding files to compare the generated `machines.go4t.dev/v1`
contracts. The CLI reads local JSON only. As above, use trusted models.
From the repository root:

```sh
old=controller/example/policies/publication
new=controller/example/policies/publication-revoke
go run ./cmd/go4t diff --before "$old/requirements.gt" --after "$new/requirements.gt" \
  --before-binding "$old/binding.json" --after-binding "$new/binding.json" --json
```

The `history-api` version 1 report nests the unchanged `model` result.
`before` and `after` pin the binding and generated CRD bytes with SHA-256.
`backward` checks whether the new API preserves the old one; `rollback`
reverses that direction. Exit 0 requires `backward.compatible`. A completed
incompatibility prints the report and exits 1. To gate rollback, exchange
the two versions, **including** their bindings and any object files.

The example admits old inputs, but the old reader cannot consume `R`.
`CODE_REMOVED` means a byte is no longer accepted. `CODE_REASSIGNED` means
the byte still parses but names a different event, even if the CRD bytes
are identical. Also inspect state changes, removed phase values, kind and
plural changes, and switches in writer, required value, key or activation.
This check assumes no migration. It is not a diff of arbitrary YAML, live
admission, RBAC, deployed binaries, or the current contents of child objects.

Add `--before-objects old.json` to check objects saved by the old API, or
`--after-objects new.json` to assess rollback of newer data. Each file is a
single namespaced resource or a Kubernetes JSON List. For example:

```json
{"apiVersion":"machines.go4t.dev/v1","kind":"Publication","metadata":{"namespace":"default","name":"article"},"spec":{"events":"AR"},"status":{"phase":"Waiting"}}
```

Use this example on the **after** side. The replay reports `default/article`
at `AR`; `A` alone still works. A stored phase can lag: it is not the starting
state. A missing snapshot is not checked. Even if all supplied objects pass,
new writes may prevent rollback. Invalid source data produces a diagnostic
instead of a compatibility report. No data or cluster is modified.

## Check history

An implication can pass even when its guard is exercised and the required
event never happened. The [broken publication model](../examples/guided/publication/model.gt)
defines `approved` as *not Waiting*. A direct jump to `Live` therefore
passes `published ⇒ approved`, without an earlier successful `Approve`.

`explore --history` checks the model's existing `step`. It does not fill in
missing transitions. Even if `check` proves every row of a generated `step`,
those equalities alone say nothing about which histories start at `initial`.

```sh
model=examples/guided/publication
go4t explore "$model" --reach Publication --analyze-vacuity --sensitivity
go4t explore "$model" --history PriorApproval
```

The first command checks the invariant (`--invariant safe` by default)
over the **state type**, separately from the reachable graph. `DOMAIN_VALID`
means all values satisfy it, `DOMAIN_UNSAT` none, and `NONTRIVIAL` some but
not all. A useful invariant can hold by construction. Only complete counts
support a domain classification. `--sensitivity` tries each different
destination of an admitted edge without editing the model, including changes
at unreachable sources. Here all 12 changes escape `safe`. The baseline,
not the number of detected edits, determines whether the check passes.
The analysis covers enums and flat Bool/enum records, at most 65,536 domain
values and 4,096 single-edge changes. The table scan and potential graphs
also share a 4,194,304-step work cap. Use `--states`, `--depth`, `--timeout`
to limit the search.

The second command deliberately exits 1 with `Publish`. Declare a finite
`History` and a `//go4t:history NAME` plan. In `//go4t:memory initialHistory
updateHistory validTransition`, the initializer takes no arguments. Both
other functions receive **prior** history, prior state, event and next
state, returning `History` and `Bool` respectively. Credit an approval only
on the successful transition; checking the result of the current event as
its own authorization would be circular. `//go4t:known historyKnown` can
classify missing initial information using a predicate on `History`.
An unknown past cannot certify a clean run. `--emit-evidence NEW_DIR`
writes `evidence.json` for a conclusive check.

Look at `pairs` for paths ending in the same state with different judgements.
`//go4t:fact receipt 3` assigns a price to a Boolean `receipt(History, State)`
sensor. In the example the cheaper `requested` fails: a request **after**
publication changes nothing about whether it was authorized. `refinement`
chooses by total price, then field count, then lexical order. A complete
cover separates those pairs only; no source, assumption or price is inferred.
Prices in `//go4t:fact` are positive integers. The optional analysis has
a 100,000-unit cap on expanded path evidence, pair-by-field entries and
separation work. Check `pairs_bounded`, `refinement.bounded` and
`refinement_error` before relying on a recommendation. A genuine violation
survives an incomplete analysis. `projection` concerns whether the state
determines the breach bit, not whether the implementation is correct.

## Collect counterexamples

```sh
out=$(mktemp -d)
model=examples/guided/checkout
go4t test "$model" --campaign Invoice --guide Bulk --trials 64 --shrink --emit-report "$out/run"
go4t test "$model" --campaign Invoice --guide Bulk --regressions "$out/run" --corpus "$out/run"
```

Both commands intentionally fail. The [invoice](../examples/guided/checkout/model.gt)
misprices orders and ships too few items. `//go4t:campaign Invoice requires
validOrder` declares a shared, optional guard. Each `//go4t:check FN` names a
Bool predicate on the same inputs. `--harvest all` (default for a campaign)
keeps going after a failed trial. `first` stops after the first failing input,
not after the first failing check. `test MODEL --property NAME --guide Bulk`
uses the campaign runner with just one predicate and defaults to `first`.
Plain `--property` and its `--replay` retain their original witness format.

- `--trials` defaults to 100 (1–100000); `--max-findings` to 32 (1–256).
  `--shrink` enables a shared 4096-probe reduction budget. `--seed` and
  `--timeout` bound generation and driver execution in the same way as a
  property test. Inspect `completion` independently of `verdict`.
- Count a failure ID once per measured input, even if a check reports it
  twice. `findings` are confirmed by fresh replay. A different failure
  encountered while shrinking is independently checked and retained in
  `secondary`, not substituted for the target. Classes are not root causes.
  Neither a cutoff nor an all-rejected run is a pass.
- `--emit-report` writes `report.json` to a new directory. `--regressions`
  replays retained failures before new trials; `--corpus` remeasures
  exploratory inputs instead of trusting old scores. Use the same model,
  tool, selector and guide. Keep reports private: they include input data.
- `//go4t:guide Bulk` groups `target` predicates and `maximize`/`minimize`
  signed Int functions on the same input. Each new hit or strict extremum
  can retain one trial. `--guide coverage` uses the results of named checks,
  not Go statement coverage. The exploration queue holds at most 64 inputs;
  at least one in four new draws stays fresh. Retention is not a verdict.

For schedules, try the [publication race](../examples/guided/publication/model.gt):

```sh
out=$(mktemp -d)
model=examples/guided/publication
go4t simulate "$model" --scenario Race --guide Approval --trials 16 --seed 42 --emit-evidence "$out/run"
go4t simulate "$model" --replay "$out/run"
```

Guide functions see each state, including the initial state. Up to 32 tapes
are retained. A branch preserves earlier choices, changes one ready action
and regenerates the suffix because the action can change future choices.
The summary counts schedules, not individual visits. The saved evidence
replays **one** selected schedule. A successful campaign means `TESTED`
against the scenario invariant, not that every target is reachable.

## Check activation

A service that never publishes trivially satisfies “publication requires
approval.” The [publication model](../examples/adequacy/publication/model.gt)
also requires a reachable publication.

```sh
model=examples/adequacy/publication
go4t explore "$model" --reach Publication
go4t explore "$model" --progress Delivery --fairness declared
```

The first command checks all sites under `//go4t:reach Publication` on
one finite graph. `reachable P` and `unreachable P` ask about existence
and absence. `sometimes P Q` needs both predicates in the **same** state.
`always P Q` requires at least one P and no P without Q. Only
`alwaysOrUnreachable P Q` accepts an inactive guard. `occurs E` requires
an allowed, credited transition: select a `taken` predicate if a no-op
should not count. By default every allowed edge counts, including loops.

See `sites` for individual witnesses, hits and checks. `traversal` describes
graph closure, **not** whether the sites passed. `VACUOUS`, `VIOLATED`
and incomplete checks are not success. `--states`, `--depth` and `--timeout`
bound exploration. `--emit-evidence NEW_DIR` writes `evidence.json`.
The second command separately checks eventual delivery under the declared
fairness. Reaching publication once does not establish progress.

Go adapters can collect named samples via `verify/reach.NewPlan`, `Sample`,
`Observe`, `Edge` and `Merge`. Use one plan per observation protocol and
distinct run IDs. Never credit an internal transition just because a grouped
command returned successfully. A missing sample is `NOT_OBSERVED`, not
proof that the state is unreachable.

## Replay a schedule

```sh
out=$(mktemp -d)
model=examples/adequacy/publication
go4t simulate "$model" --scenario Race --seed 42 --emit-evidence "$out/run"
go4t simulate "$model" --replay "$out/run"
```

`//go4t:scenario Race safe` selects the invariant (`safe` by default).
Each `//go4t:at T ID EVENT [fault]` schedules a unique action at a
nonnegative virtual tick. In the example approval and publication are
both ready at tick 1; the retry at tick 2 counts against the fault budget.
A `fault` marker accounts for the event, not an implicit change to its
effect: the model defines what happens. One completed run is only `TESTED`.
Scenarios support immutable scalar records and enum states. Simulation
rejects `allowed`, `taken` and `enabled` selectors rather than bypassing
a declared guard. The defaults are seed 1, 1000 steps, 1000 pending
actions, 1000 fault actions, quantum 1, and a 30-second execution timeout.

Use `--time-mode idle` to jump when nothing is ready, `explicit` to include
advancing in the choices, or `bounded` to force advancement after `--quantum`
ready actions when a later timer exists. `--steps`, `--max-time`,
`--max-pending`, `--max-faults` and `--timeout` cap execution. A cutoff is
not a passing run. Reuse `evidence.json` via its directory, not as commands.
The model and tool must match. The replay consumes decisions, **not** stored
responses. Changed choices are drift; different fresh observations under
unchanged decisions indicate nondeterminism.

For Go tests, `verify/simulation.Run` controls explicit callback boundaries
and `Enumerate` explores the ready choices by resetting actors. They do not
preempt arbitrary goroutines. `Network` models independent requests and
replies. The adapter owns durable data and any previously recorded snapshots.
Losing a reply, restarting a client or canceling a wait does not undo a commit.

## Generate and replay inputs

```sh
out=$(mktemp -d)
model=examples/adequacy/postage
go4t test "$model" --property memberRate --trials 100 --shrink --emit-witness "$out/bug"
go4t test "$model" --replay "$out/bug"
```

Both commands deliberately fail: [checkout](../examples/adequacy/postage/model.gt)
charges members. The standalone `//go4t:property memberRate requires validOrder`
selects a public monomorphic Bool predicate and an optional same-signature
guard. The guard rejects nonpositive quantities; rejecting all inputs does
not count as a pass. `--seed` makes generation repeatable; `--shrink` tries
smaller inputs within the declared domain. Replay the emitted `witness.json`
via its directory with the same source and tool. Treat witnesses as test
inputs: they may contain private values. Do not commit them indiscriminately.

The default is 100 trials (1–100000), seed `0x674f3474`, and a 30-second
execution timeout. `--shrink` allows 4096 probes. Inputs can include
`Int`, `Bool`, `String`, `Float`, nullary enums, records and bounded lists
(length 0–3). The compiler caps the expanded input at 1024 nodes. The
witness file must fit in 8 MiB. Use the Go API for custom domains and
bounded recursive trees.

This path is separate from ordinary `go4t test` and `sample(N)`. Passing
generated cases is `TESTED`, never a rewrite lemma or mathematical proof.
The `verify/property` Go API also accepts regression tapes before new draws,
typed codecs and a differential check. `verify/decision` encodes each
choice with its site, kind and ordered alternatives or exact bit width.
Always check `Finish` for a stale suffix.

## Check recorded calls

A lost reply is not a rollback. The [reservation](../examples/counterexamples/reservation/reservation.gt)
charges 10 exactly once. One client lost the reply and another retried.
No sequential ordering explains a balance of 80. Run on trusted sources:

```sh
dir=examples/counterexamples/reservation
go4t check "$dir"
go4t linearize "$dir" --history "$dir/double-charge.json" --shrink prefix
```

The second command exits 1. Event 7 is the first impossible **response**.
Change both balances to 90 in a copy for a legal history. `order` gives
call IDs, not array positions. A legal history exits zero but tests this
history only. Check laws separately.

Use a JSON array of calls like
`{"id":3,"client":2,"invoke":4,"return":5,"input":"Commit","output":0}`.
Use unique positive IDs and one sequence of distinct positive ordinals
for all invocations and returns, not unsynchronized wall clocks. A client
may have overlapping requests. Omit **both** `return` and `output` only
for a known pending call. It may have no effect, or take effect once after
invocation, even after a later read. Record observed refusals as replies.
Do not use a partial log that might omit entire operations.

The CLI expects `initial() State` and `apply(State, Operation) (State, Reply)`.
Use an immutable record or enum for `State` and a nullary `Operation` enum.
Replies are signed `Int`, `Bool`, nullary enum names, or sums with nullary
and single-`Int` constructors such as `OK | Value(Int)`. For the latter
encode `{"tag":"OK"}` or `{"tag":"Value","value":90}`. Use no JSON nulls.
The regular history file is limited to 1 MiB, the engine to 4096 calls.
`--configs 100000` and `--timeout 30s` bound execution, excluding compilation.
For an incomplete prefix search look at `prefix_outcome` separately from
the original violation. `--emit-evidence NEW_DIR` saves `evidence.json`
only for a decided history. It includes the history digest, not the input
values. Keep the original calls for replay.

`replay.Recorder[Op, Reply]` records these boundaries in one process via
`Invoke`, `Return` and `History`. Its zero value is usable concurrently.
Keep referenced payloads immutable. Go callers can use `linear.Check`,
`linear.Replay` (validate an order) and `linear.FirstBad` from `verify/linear`.
Use a pure `Model` and a positive `Limits.Configs`. A cutoff is not a
negative answer. To try fewer commands, reset and **run them again**;
dropping a recorded write can make a valid read look impossible.

### Isolate conflicting responses

```sh
out=$(mktemp -d)
dir=examples/counterexamples/reservation
go4t linearize "$dir" --history "$dir/double-charge.json" --shrink core --emit-evidence "$out/core"
go4t linearize "$dir" --history "$dir/double-charge.json" --check-core "$out/core"
```

The search exits 1 on a conflict. A successful **certificate check** exits
zero because it verified the conflict, not because the history became legal.
Use the same history, model, tool and limits. `core.required` holds response
IDs; all other calls may still take effect after invocation. Each entry in
`core.necessity` is a legal order after relaxing one more response.
This is inclusion minimal, not necessarily smallest. A balance of 80 is
impossible by itself. That does not tell you how to trigger the double charge.

## Reduce a counterexample

```sh
out=$(mktemp -d)
model=cmd/go4t/testdata/contract/write.gt
go4t explore "$model" --invariant safe > "$out/bad.json"
go4t shrink "$model" --witness "$out/bad.json" --emit-witness "$out/reduced"
go4t explore "$model" --replay "$out/reduced/witness.json"
```

The first and last commands deliberately exit 1. The middle command exits
zero for a confirmed reduction, even if this breadth-first counterexample
cannot get shorter. Use an ordinary uncontracted report. Its event names
are checked before replay; the result belongs to the selected model, not
to an unverified source named by the input. `--invariant` defaults to
`safe`, `--budget` to 10000 probes, `--timeout` to 30s. Output directories
must be new. `evidence.json` describes the reduction, `witness.json` is
the replay input.

For a loop from `explore --progress Cleanup`, use `shrink MODEL --progress
Cleanup --witness FILE` with the original fairness mode and graph bounds.
The loop must close on the concrete state, keep an obligation pending and
satisfy fairness under replay. This requires the original model and tool.
Use `--emit-witness` and pass `witness.json` to `explore --progress Cleanup
--replay`. Do not substitute a finite execution for an infinite counterexample.

For Go, `verify/shrink` exposes `Sequence`, `Int64` and `Minimize` with
typed probes. `verify/temporal.Shrink` handles lassos. `replay.Shrink` retains
its API. A probe must fix its subject and protocol, preflight, reset and
return a `verify.Assessment` with a stable `FailureID` on failure. Only
a complete sweep and final replay certify local minimality. A sequence
may still have a shorter witness requiring several simultaneous deletions.

## Test the requirements

```sh
dir=examples/counterexamples/seats
go4t mutate "$dir/seats.gt" --plan "$dir/weak.json" --suggest-laws
go4t mutate "$dir/seats.gt" --plan "$dir/strong.json"
```

The [weak plan](../examples/counterexamples/seats/weak.json) checks only
nonnegative counts. Resetting the used count to 1 survives (exit 1).
The optional diagnostic looks for a checked distinguishing law: `Retry`
changes the total from 7 to 8. Only after reviewing that requirement do
we name `conserve` in the [strong plan](../examples/counterexamples/seats/strong.json).
The same change is then `CAUGHT`. No source or requirement is rewritten.

Supply one trusted, import-free model file and a strict JSON plan. Each
mutant names a unique substitution `from` → `to` inside `step` and an
`expect` list of acceptable property names. All mutants have to be caught.
Inspect `results`, the property-by-mutant `cells` and `cover`. A minimum
applies only to these mutations. Unobserved cells and a `--cover-budget`
cutoff cannot certify a minimum. `--emit-report NEW_DIR` saves `report.json`.

Use `--analyze-survivors` to diagnose why a declared change escaped the
gate. Interpret the result only at the instrumented boundary: a branch
might not execute, a local difference may be masked, or the observation
may miss it. Incomplete evidence is `UNKNOWN`, not equivalence. With both
diagnostic flags, only `MISSING_PROPERTY` triggers a law search.
`--guide-survivors` implies analysis. Inspect `diagnosis.probes` for the
paired event paths used to look for an informative difference. A selected
probe does not change the gate, its coverage or the original failure.
The CLI compares the model states supplied to predicates after a direct,
unguarded event-arm change on a flat Bool, Int or String record. If it
cannot establish which fields were read, it returns `UNKNOWN`. For an
instrumented implementation, `mutation.Diagnose` accepts paired traces
including the local, final and actually observed values. A diagnosis
explains that pair, not all executions of the implementation.

Go tests can call `mutation.Evaluate` and `mutation.Coverage` in
`verify/mutation`. Pin the baseline and variant independently; keep the
specification, adapter, scope and limits identical. `ConformanceResult.Assessment`
preserves the full difference. Include only public labels in failure IDs:
their equality is exact, not a match on diagnostic text or trace position.
Never treat a compile error, timeout or stopped proof as detection.

## Compare model traces with Go

```sh
out=$(mktemp -d)
go4t explore controller/finalizer/model --conformance Cleanup \
  --coverage transitions --emit-traces "$out/review"
```

`EXHAUSTIVE` covers the **model**: 748 states, 11,220 labeled edges including
7,174 self-loops. The shortest access paths are shared across a suite of
10,473 traces. `--states`, `--edges`, `--depth`, `--steps` (total path
length) and `--timeout` bound generation. Use a new destination outside
the input directory. An incomplete search produces no suite.

[The model](../controller/finalizer/model/lifecycle.gt) declares the safe
projection explicitly. Only include information you can share in a report.

```go4t
//go4t:conformance Cleanup
//go4t:observe boundary
//go4t:effects required
//go4t:reads Primary Database ObserveProvider Current
```

`boundary(State) Observation` returns a flat record of Booleans and enum
values. Optional `required(State, Event, State) List[Effect]` returns
ordered checkpoints, including reads. Missing, reordered and extra operations
are distinct from the final state. `//go4t:cost` can name a function with the
same inputs returning a nonnegative `Int` call ceiling. Filtering optional
reads must not drop an authorization check or hide a write.

In a Go test, pass `suite.json` to `replay.DecodeSuite` with the
`suite_sha256` from a **trusted** producer report. Pin that value independently;
a digest from an untrusted bundle does not authenticate it. Keep the test,
target, adapter, and plan build IDs current. `replay.Conform` runs only
test-owned commands. A nil path list requests the complete one-to-one
cover. For a grouped plan, supply explicit command paths and a pre-state
`Expand` function. The test owns reset, fault injection, read-only observation
and cleanup. The existing one-to-one `replay.Run` contract is unchanged.

The [Reconciler example](../controller/finalizer/conformance_api_test.go)
compares five scenarios using a fake Kubernetes client and the real disk
Store. One `Reconcile` can cover several model events. A match at its return
is **not** evidence that each intermediate state was observed. See the
separate `mapped`, `traversed`, `observed`, `matched` and `model` counts.
`MATCHED` means `TESTED` on those paths only. Run the example in the
controller module with its own Go version:

```sh
(cd controller && go test -tags conformancepoc ./finalizer -run '^TestConformanceAPI$')
```

Other checks use the same comparison boundary:

- `verify/conformance.Refine` compares two finite deterministic transition
  systems; only a closed detail graph can give `EXHAUSTIVE` for that relation.
- `replay.Distinguish` tries the same suffix after different histories.
  `replay.Shrink` rechecks a difference after deletions; one-minimal does
  not mean shortest. Experimental `replay.Suggest` returns possible extra
  facts, not proof that an abstraction is sufficient. See the [combined
  example](../cmd/go4t/testdata/conformance/api_test.go).
- `replay.Unfold` checks a progress search and its matching model replay
  against a finite, predeclared command expansion. `PREPARED` does not run
  Go. `replay.ConformLoop` also executes the frozen mapping. Even a
  matching finite run does not prove implementation liveness.
- `--contract` and `--receipt` apply to the reference model. The report
  remains available with a blocked gate (exit 1); a Go match cannot
  discharge a scheduling assumption. See [ADR 0051](adr/0051-trace-conformance.md).

For resettable Go adapters, `replay.Refine` accepts a `SnapshotAdapter`
with `Save`, `Restore` and `Release`. Snapshots are multi-use and belong
to one session. Include durable state, pending messages, timers and cached
reads, or use `Distinguish` without snapshots. A candidate split must
reproduce from reset on **both** paths. A restoration-only discrepancy is
`SNAPSHOT_DRIFT`. No split within the limits is `INCONCLUSIVE`. Limit
prefixes, suffixes, probes, total snapshots and realizations per model row.
Use `replay.Separate` with observed Boolean facts **before** serialization:
the private values are deliberately not exported. The
[Finalizer fixture](../controller/finalizer/snapshot_test.go) demonstrates
explicit command boundaries, not process or live cluster snapshots.

For stateful fixtures `replay.GenerateCommands` builds the reachable product
of the pinned suite and `replay.Capability` before minimizing commands. Pass
the resulting plan to `replay.ConformCommands`; it rechecks expansion rules
before reset. Keep extra histories even at merged endpoints. The [Finalizer
example](../controller/finalizer/commands_test.go) distinguishes product and
quotient coverage from traversed and directly observed model transitions.
`abstraction.DiagnoseProjection` instead tests an old Go projection on a
newly checked model and reports merged histories and a separating suffix.

## Check eventual completion

Can cleanup stay pending forever, even though it is safe to wait? From
the checkout root, try the [Finalizer model](../controller/finalizer/model/lifecycle.gt):

```sh
model=controller/finalizer/model
out=$(mktemp -d)
go4t explore "$model" --progress Cleanup --suggest-fairness > "$out/loop.json"
go4t explore "$model" --progress Cleanup --replay "$out/loop.json"
go4t explore "$model" --progress Cleanup --fairness declared
go4t explore "$model" --progress Cleanup --fairness declared --contract "$model/cleanup.json"
```

The first two commands deliberately exit 1. By default `--fairness none`
does not assume delivery or scheduling. A restart can erase the plan after
every observation. `witness.prefix` reaches a loop; repeating `witness.loop`
never finishes an obligation that started at `pending_from` (the number
of prefix events already taken). Replay checks the trigger, continued
absence of the goal, closure of the complete state and fairness on the loop.
This is not a shortest-path guarantee. A corrected model can yield `TESTED`
(exit 1) on the same uncontracted trace, not a universal result.

The third command selects the assumptions written in the model:

```go4t
//go4t:progress Cleanup
//go4t:when deleting
//go4t:eventually released
//go4t:taken cleanupTaken
//go4t:weak Observe DeliverClose FinishClose
//go4t:strong Submit
```

`when` and `eventually` name state predicates. Once triggered, the goal
must hold now or later, even if the trigger disappears. Weak fairness
requires execution if an action stays enabled. Strong fairness also covers
an action enabled repeatedly but intermittently, such as submitting a plan
that a restart can erase. Both apply to the specified event, not to a
particular request ID. `EXHAUSTIVE` is conditional on the chosen assumptions,
not a guarantee about a real scheduler or provider.

The optional `allowed` predicate `(State, Event) Bool` filters **edges**;
`taken` takes the before state, event and after state, and credits an
**occurrence**. Both default to true. Optional `enabled(State, Event) Bool`
must match allowed and credited; otherwise it is derived. A no-op can earn
credit. A state without any allowed edge stutters forever (`@terminal`).
Use `--states`, `--depth`, `--edges` and `--timeout` to bound the graph.
An incomplete search never establishes progress. An unreachable trigger
is `UNKNOWN`, not success.

`--suggest-fairness` returns a separate `suggestion` without changing the
main verdict. List possible actions with `//go4t:candidates A B`; otherwise
the declared actions are used, or all events if there are none. The result
includes a failing loop for each assumption weakened one level (strong to
weak, weak to none). Other minimal solutions may exist. If even the strongest
choices leave a fair violation, `suggestion.impossible` gives one.

The last command still exits 1: the [example contract](../controller/finalizer/model/cleanup.json)
has no external evidence, so adoption is `BLOCKED` even when the model passes.
Changing the selected fairness changes the evidence subject. Reuse the
same mode and contract for attributed replay. See [ADR 0050](adr/0050-temporal-verification.md)
for the exact boundaries; this mode does not check safety or arbitrary populations.

## Verify a population of identical workers

Does a delayed release by a retired writer allow two new writers to run
at once? In [writers.gt](../cmd/go4t/testdata/populations/writers.gt) a
worker sees the shared busy bit, its own state and the next event. It
cannot see its index, the population size or another worker's identity.

```sh
models=cmd/go4t/testdata/populations
out=$(mktemp -d)
go4t prove "$models/writers.gt" --population Writers --strengthen auto --emit-proof "$out/proof"
go4t check "$out/proof"
```

`//go4t:shared` and `//go4t:participant` name the two state types. Provide
`initialShared()`, `initialWorker()` and a `//go4t:transition` function
returning the new shared and local values as a tuple. Declare at least one
Bool requirement: `global` on shared state, `local` on shared state and
one worker, `pair` on shared state and **two distinct positions** in both
orders, or `effect` on the shared state, acting worker and event before
the transition. Use Bool, flat Bool records or nullary enums for state and
a nullary enum named `Event`. See the [full contract](../SPEC.md) for
restrictions. `--candidate busyIfWriter` supplies the writer helper explicitly.

`PROVED` covers every fixed finite population of at least one worker and
every finite history, including histories that switch actors at each step.
The proof includes structural induction over lists, not just checks on two
or three workers. On failure a three-worker diagnostic can expose a concrete
trace. Exhausting that diagnostic is **not** proof.

For a fixed number of workers, compare labeled and permutation-reduced BFS:

```sh
go4t explore "$models/delivery.gt" --population Delivery --size 3
go4t explore "$models/delivery.gt" --population Delivery --size 3 --symmetry auto
```

Expect `EXHAUSTIVE` with 216 states and 56 representatives respectively.
Both cover only three receivers. A counterexample's `trace` uses concrete
zero-based actor IDs, not sorted slots. Replay it with `explore` and the
same population name and `--size`, adding `--replay report.json` **without**
`--symmetry`. You can replay against a fix with the same event alphabet.
`TESTED` means that one trace was safe and exits nonzero. Do not group actors
with different rules or identity-dependent privileges into this model.

## Verification contracts

Use `--contract FILE` on `synth --against` or `explore` to check what the
model assumes about its inputs and its environment. Without this option,
there is no adoption gate and external assumptions are **untracked**. The
flags do not change the proof rules or remove any inputs or transitions.
Run the examples from a checkout with a matching compiler.

### Does the projection preserve a distinction?

```sh
fixture=cmd/go4t/testdata/retirement
out=$(mktemp -d)
go4t synth "$fixture/retirement.gt" --against "$fixture" --func decide \
  --domain "$fixture/domain.json" --contract "$fixture/contract.json" \
  --emit-go "$out/review"
```

The [contract](../cmd/go4t/testdata/retirement/contract.json) checks the
Boolean arguments actually sent to the two stages on 1,152 raw inputs.
`fact` + `expect` checks a particular field against an independent expression
on `x`. `preserve` asks whether the complete stage input still distinguishes
the two answers to a question about `x`, even if the result ignores that
distinction. It accepts an inverted encoding, but not two inputs with the
same facts and opposite answers. Inspect `contract.projection` for the
witness, the common row and the differing raw paths. `raw` still compares
the entire Go result independently. Use synthetic inputs, not credentials.

These expressions use the `//go4t:fact` fragment and domain requirements
above. A constant observation can pass: check the `true` and `false` counts.
Budgets: 64 claims, 16 million observation evaluations and one million
representative slots. Exceeding a budget gives `BOUNDED`, not a proof.

### Reproduce a model failure in an application test

```sh
fixture=cmd/go4t/testdata/contract
out=$(mktemp -d)
go4t explore "$fixture/write.gt" --contract "$fixture/receiver.json" > "$out/search.json"
go4t explore "$fixture/write.gt" --contract "$fixture/receiver.json" \
  --replay "$out/search.json" > "$out/replay.json"
```

Both commands deliberately exit **1**. Require `COUNTEREXAMPLE` in both,
not just a nonzero exit. The trace is `Send, Revoke, Fence, Arrive`. A
queued write can arrive after revocation. Confirm it on the **source** model
with the same compiler, contract, invariant, files and limits. With a
contract the model must be self-contained go4t, not a `go:` import.
Unflagged replay remains available for older reports and changed models.

Pass both JSON byte slices to `replay.Run` in a trusted Go test. Implement
`Reset`, `Apply` and `Observe`, map the entire alphabet to test actions, and
supply a predicate returning the violated invariant name or `""`. The
[receiver test](../cmd/go4t/contract_test.go) compares two target builds
against the same trace. `REPRODUCED` requires the same violation at the same
prefix; `DIVERGED` means a different violation or prefix. `INCONCLUSIVE`
covers missing observations or execution failures. `NOT_REPRODUCED` only
means this trace passed (`TESTED`). Explore the corrected model separately.

### Require evidence before adoption

A version-1 contract names the Go function or model invariant as `target`.
Each [assumption](../cmd/go4t/testdata/contract/receiver.json) describes an
external statement. Its optional `stage` or `event` must exist. Pin `test`,
`build` and `scope` under `evidence` to accept an observation. Run once to
obtain `contract.subject_sha256` and `contract.contract_sha256`. Have the
trusted test produce a JSON receipt with these fields:

| Receipt fields | Contents |
| --- | --- |
| `version`, `assumption` | `1` and the assumption ID |
| `subject_sha256`, `contract_sha256` | The two hashes from that exact run |
| `test`, `build`, `scope` | The pinned test, immutable implementation build and environment |
| `outcome` | `SUPPORTED` or `REFUTED` |
| `artifact`, `artifact_sha256` | A regular sibling file name and the lowercase SHA-256 of its bytes |

Rerun with `--receipt FILE` for each observation. No manifest executes a
command. Hashes detect mismatched bytes, **not** who produced them. An
unverified dependency is `OPEN`; an obsolete receipt is `STALE`. A matching
refutation wins. A supported observation does not prove a universal claim.

Read both `verdict` and `contract.gate`. An `EXHAUSTIVE` model with an open
assumption is `BLOCKED` and exits nonzero. Only a successful verdict with
`READY` exits zero or publishes a native review directory. Use stdout even
when publication is blocked. See [ADR 0046](adr/0046-verification-contracts.md)
for the identity and trust boundaries.

## Generate a controller

The [controller example](../controller/example) supplies two namespaced Go
APIs for OwnedConfigMap and a composed WebApplication. From the repository
root, run the following before importing the generated packages:

```sh
cd controller
go generate ./example ./finalizer
go test ./...
```

In a consuming Go module, depend on both `github.com/reoring/go4t`
and `github.com/reoring/go4t/controller` at compatible revisions. Run the CLI
with that module's Go toolchain. For a `Message` type in `example.org/api/v1`,
save this as `message.gt`:

```text
package message
//go4t:owned-config-map example.org/api/v1.Message Spec.Suspended Spec.Message message
law maintain() { intent(false) == Maintain }
law suspend() { intent(true) == Pause }
```

`go4t controller message.gt -o generated/message` resolves the two exported,
non-optional Go field paths (`bool`, `string`) in the current module and
checks the composed `policy.gt` and Go package. Use a dedicated output directory.
Register the primary and core types in your manager's scheme and call
`(&message.Reconciler{Client: mgr.GetClient()}).SetupWithManager(mgr)`.
The manager needs read/watch access to the primary and ConfigMaps and create
and patch access to ConfigMaps. It watches even foreign occupants at the same
key, but never adopts them. Do not run competing writers for a projection.

`Maintain` creates a same-name owned ConfigMap or repairs only `data["message"]`.
`Pause` issues no mutation; it neither deletes the child nor cancels a request
already sent. The [recipe](adr/0038-controller-recipes.md) proves the pure
decision, not cache freshness, API acceptance or eventual garbage collection.

### Derive a history operator

Run in a trusted Go module with compatible `go4t` and `go4t/controller`
dependencies. Generation compiles and executes the model and checks the final
Go package; a temporary directory is not a sandbox. From this checkout:

```sh
cd controller
go run github.com/reoring/go4t/cmd/go4t controller example/policies/publication/requirements.gt --machine-binding example/policies/publication/binding.json -o out/document
go run github.com/reoring/go4t/cmd/go4t controller example/policies/configmap/requirements.gt --machine-binding example/policies/configmap/binding.json -o out/settings
go run github.com/reoring/go4t/cmd/go4t check out/document/source
go run github.com/reoring/go4t/cmd/go4t check out/settings/source
```

The [requirements](../controller/example/policies/publication/requirements.gt)
supply `State`, `Event`, `initial`, `goal`, `safe`, `receipt` and `retain`,
not `step` or controller directives. See the [history profile](adr/0068-history-machine-synthesis.md)
for the prior-bit semantics and bounds. Only a unique complete table is usable.
The [binding](../controller/example/policies/configmap/binding.json) names
`kind`, `plural` and exactly one distinct uppercase ASCII letter per event.
Use 1–59 alphanumeric characters starting with an uppercase letter for `kind`
(the API adds `List`), and 1–63 lowercase letters or digits starting with a
letter for `plural`. Choose a module-relative Go import path without spaces
or `vendor` components for the output.
For example, `{"kind":"Notice","plural":"notices","events":{"Approve":"X","Publish":"Y"}}`
uses the publication model with different wire codes.

Import `<output>/operator` and call
`(&operator.Reconciler{Client: mgr.GetClient()}).SetupWithManager(mgr)`.
`operator.Object()` creates a namespaced `machines.go4t.dev/v1` object;
`operator.Project(events)` replays the complete, append-only `spec.events`
string (0–64 codes) for the current UID. The application installs `crd.yaml`,
supplies the manager, grants get/list/watch on the primary and ensures a single
writer. By default only `status.phase` is updated (grant status update).
With `"configMap":{"when":"Enabled","key":"message"}`, register core types
and grant get/list/watch/create/patch on ConfigMaps instead of status access.
The controller maintains only the named key from the required string
`spec.value` on a same-name, exactly owned ConfigMap. Pause does not delete it
or atomically cancel an in-flight child write. Do not use for immediate revocation.

Use a fresh directory in the same module each time. Compare `binding.json`,
`machine.ir.json` (including the initial state), `source/`, `crd.yaml` and
`operator/` after regeneration from **both** inputs. `report.json` records
input and artifact digests, search, product coverage, row proofs and Go checks.
It is neither an API guarantee nor a scalar `--check-bundle` input.

### Release approval example

The [release requirements](../controller/example/policies/release/requirements.gt)
use `A` (approve), `P` (publish), `R` (cancel pending approval) and `W`
(withdraw). `APR` keeps delivering the approved artifact. `APW` stops
maintenance; `APWP` cannot restart it, but `APWAP` can. A breaking proposal
to reinterpret `R` is rejected before updating any persisted release.

From `controller/`, with `KUBEBUILDER_ASSETS` set to the envtest binary
directory, run `go test -count=1 -v -run '^TestReleaseApproval$' ./history`.
It generates five versions in a separate consumer module and tests them
against an isolated API server. Without those binaries only the generation
and history comparisons run. Use `-artifacts -outputdir DIR` to keep the
generated packages, inputs, snapshots and compatibility reports.

The example requires a trusted event writer and the separate, fixed
[admission policy](../controller/example/policies/release/admission.yaml).
The generated CRD alone does **not** freeze `spec.value`. Admission binds
one digest to a UID, starts with an empty log, accepts at most one new
event per update and reserves slot 64 for `W`. Use a new release for a new
digest. The policy does not authenticate approvers or verify artifacts.
Delivery means maintaining `data.artifact` in the owned ConfigMap. Withdrawal
neither deletes earlier copies nor fences in-flight writes.

### WebApplication: multiple children, one writer

The [four laws](../controller/example/policies/web/policy.gt) decide when to
pause, which unmet dependency to report, and when to maintain the application.
`go4t controller` supplies the `Observation` type and `intent` signature.
Do not add a second signature or send a controller input to `go4t synth`.
From the `controller` module:

```sh
go run github.com/reoring/go4t/cmd/go4t controller example/policies/web/policy.gt -o example/web
go run github.com/reoring/go4t/cmd/go4t check example/web/policy.gt
```

The four directives bind two namespaced Go types, three gating inputs, four
workload fields and the primary's `Ready` condition. Both references require
an exact name and UID. The Database must report `Ready=True` for its current
generation. The Secret check uses live identity in the observed metadata, not
credential contents. The policy may choose which unmet gate wins when both
are missing; it cannot allow maintenance through either gate or permanently
pause an eligible application.

Register the generated reconciler with the existing manager. It observes the
primary, dependencies and same-name children, then makes **at most one write**
per pass. A changed non-ready condition goes first, then ConfigMap, Deployment
and Service repair in order. `Ready=True` requires a subsequent observation of
current projections and an available rollout. Consumers must check
`observedGeneration`. Deletion bypasses dependency reads and relies on owner
references and Kubernetes garbage collection, not an implicit finalizer.

The application supplies schemes, CRDs with a status subresource, and scoped
permissions: get/list/watch the primary, Database, Secrets and three child
kinds; patch primary status; create/patch the children. Metadata-only watches
do not reduce the authority of Secret RBAC. A name-based Secret mount does
not pin a UID; a successful dependency read cannot fence an in-flight
cross-object write. See [ADR 0039](adr/0039-controller-composition.md) for
the ownership, wake-up, retry and cleanup contracts.

### External cleanup and replay

[Finalizer](../controller/finalizer/reconciler.go) is a separate, opt-in Go
adapter. Its generated policy is included so consumer modules need no
generation step to import it. Supply `Client`, `NewPrimary`, `Provider` and a read-only `Live`
classifier. Its [example](../controller/finalizer/reconciler_test.go) binds
a ConfigMap UID to an external registration. It persists the finalizer before
submitting work and removes only its own entry after observing a durable
`Closed` receipt. The deletion path neither waits for the Database nor requests
a fresh grant. A DELETE acknowledgement alone is insufficient.

The [local provider](../controller/workflow/store.go) stores the actual
registration and its grant in a private directory on a filesystem supporting
directory `flock`, atomic rename and `fsync`. All handles must share a
nondecreasing receiver clock. Only the grant issuer calls `Authorize` or
`Revoke`. `Apply` checks the operation key, epoch and exclusive deadline under
the lock; `Close` permanently fences that key. This is a local example of
receipt semantics, not a distributed lock for arbitrary external services.
Use a new owner UID for a new operation.

After generation, run these from `controller/` to check the models:

```sh
go build -o ./go4t-check github.com/reoring/go4t/cmd/go4t
for model in example/model finalizer/model workflow/workflow.gt; do
  ./go4t-check check "$model"
  ./go4t-check explore "$model" --invariant safe
done
./go4t-check test example/model
```

For a negative control, `./go4t-check explore finalizer/model --invariant
deadlockMutant > trace.json` finds a cleanup path blocked by a lost dependency.
`./go4t-check explore finalizer/model --invariant safe --replay trace.json`
checks the same events under the safe invariant. Expect `COUNTEREXAMPLE` and
then `TESTED`, both nonzero. Exhaustion applies only to the finite model.

## Keep production code in Go

Run from a trusted checkout with a Go toolchain. No generated files or go4t
runtime dependencies are needed in the target. Put `//go4t:verify` immediately
above each Go function to expose to a law, including unexported functions.
See [the Go source](../examples/direct-go/policy/decision.go) and
[its sidecar](../examples/direct-go/check.gt). Only `check` binds relative
`go:./policy` and `go:../policy` imports from the importing file's directory.
Without an alias the annotated names are available unqualified; with an
alias use `alias.name`. Use `proof { auto }` for bounded search; the optional
Z3 fallback and [trust boundary](laws-trust.md) apply.

```sh
go4t analyze ./...
go4t check ./...
go4t verify --base origin/main --head HEAD
go4t verify --base HEAD --func decide --engine finite --ints -1:10
go4t explore ./... --invariant safe
```

`analyze` reports extractability, including unmarked functions. Recursive
`check` reports bare extractions separately: an annotation alone proves no
law. `explore` selects machines by `initial` and `step`. Recursive package
discovery skips nested modules, hidden directories, vendor, testdata and
generated directories. Run separately in each module.

`verify --base` needs no annotations or go4t translation. For example, a pure
Go shift can be compared on a finite domain even though `extract` and SMT do
not support shifts. Omit `--head` for current files,
including nonignored untracked Go sources. Select a subtree or `.` for one
package. Results are JSON lines with directory and function; added, removed
and unsupported declarations do not pass. The scope is the selected active
build and package-local dependencies, not downstream integration or all
architectures. `--func` restricts this claim to one spelling. The default
uses SMT for supported scalar changes when Z3 is available, finite comparison
otherwise. Explicit finite domains select the finite engine. No successful
exit on empty selection, a bound, missing domain or an inconclusive result.
Input and output record fields are matched by their exported spelling;
same-package wrappers can read private fields without unsafe operations.

## Observation freshness

A decision can be correct for the input it received and still use an old
clock reading. Run this example from the checkout root:

```sh
cd examples/freshness
go4t freshness deadline.gt
go4t freshness deadline.gt --go before --func Reconcile > old.json
go4t freshness deadline.gt --go before --func Reconcile --replay old.json
go4t freshness deadline.gt --go after --func Reconcile --against before
```

The second and third commands intentionally exit 1. The
[policy](../examples/freshness/deadline.gt) states that time can advance
during a wake request lookup, but the deadline cannot change. Once `due`
is true it stays true. The opposite guard, `!due`, can become false when
the clock advances by one nanosecond to the deadline. In the [old Go
function](../examples/freshness/before/gate.go) this affects `Open`, not
`Drain`. The [new one](../examples/freshness/after/gate.go) reads the
clock **after** the lookup. No intervening call needs a stability proof.

Use one `.gt` file without imports or extern declarations. Give `World`
public `Int`, `Bool` or `String` fields. Name Go functions as `name` and
methods as `Receiver.Method`, including for `--func`. These comments are
interpreted by `freshness`, not by `check`:

| Directive | Meaning |
| --- | --- |
| `//go4t:stable due under timePasses` | Check `due(old) && timePasses(old, next)` implies `due(next)`. Use `!due` for the opposite claim. |
| `//go4t:observe drainDue due Gate.Now` | `drainDue` returns the predicate `due` for the instant supplied by `Gate.Now`. A saved clock reading keeps its age. Omit the clock for a direct observation. |
| `//go4t:interfere Gate.ObserveWakeRequest timePasses` | On return the environment may have taken any step allowed by `timePasses`. |
| `//go4t:require Gate.Open !due` | Every path to `Open` must establish `!due` and preserve it until the call. Repeat for additional requirements. |
| `//go4t:pure logDecision` | Trust a call not to change the modeled world. Do not use this to ignore a blocking call. |

Without `--go`, the JSON `obligations` are the explicit `stable` declarations.
With `--go`, the command checks only obligations derived from the selected
function. For each guarded operation, `uses` gives the observation,
intervening calls and consumption sites. The analyzer follows local Boolean
bindings, branches, early returns and short-circuit evaluation. An unguarded
use fails even when other paths recheck. Unsupported control flow and
unclassified calls do not pass. The analyzer stops above 1,024 paths.
Use `--against` to analyze the same name in
an older package. A successful comparison requires the candidate to pass
and the baseline to be conclusive; this is not return-value equivalence.

`PROVED` means the checker accepted the generated law. `EXHAUSTIVE` covers
the analyzed Go paths under the supplied bindings. `checked` counts explicit
claims or path requirements, not real executions. On proof failure a limited
search runs generated Go predicates on pairs of Worlds (both Booleans,
integers `0, 1, -1`, strings `""`, `"a"`, `"b"`; up to 100,000 pairs).
Only an actual violation yields `COUNTEREXAMPLE`. A miss is inconclusive. `--timeout` bounds
each witness execution (default `30s`, excluding compilation). Save stdout
from a single failing check for `--replay` with that same selection. Replay
reruns the saved pairs, not the proof or the application. It never exits
zero. Use a fresh check after moving or removing a call.

Trust the policy and source being checked. Each binding describes one logical
resource, including the identity of its clock and deadline. The checker does
not validate the summaries, prove that a path occurs in production, or bound
the delay between sending and accepting an operation. For that last distinction,
run `go4t explore examples/verified-time` from the checkout root. Compare the
`safe` invariant with `--invariant stale` (cached decision) and `--invariant
unguarded` (late delivery without a receiver check).

## Checking a refactoring

Work with **trusted, pure, terminating code**. The driver builds in a temporary
module, not a sandbox. Running it can run Go package initializers. It compares
return values, not side effects, transport retries, timing or observation
freshness. Model significant effects as explicit trace values. Run `check`
separately for proofs.

```sh
go4t extract ./controller --func decide -o original.gt
go4t check simplified.gt
go4t verify --against ./controller simplified.gt
go4t verify --against ./controller --engine smt simplified.gt
go4t explore examples/verified-lifecycle --invariant safe
```

Put the single target before or after the options. A Go file selects its
containing package, respecting build tags; tests are excluded. `extract`
uses the typed bodies, preserves lexical binding and tuple assignment order,
and turns joins into local continuations. It accepts bool, int64, string,
named value records, field reads, local assignments, branches, switches,
early returns and supported local calls. It accepts `int` on 64-bit targets,
resolved scalar constants, `strings.EqualFold`, `strings.TrimSpace` and
`time.Time` observations (`Before`, `IsZero`, `Add`). Unrepresented input
fields must be unobserved; projected records cannot be returned or compared.
Loops, recursion, pointer access, channels, goroutines, other foreign calls
and reads of mutable globals are rejected. Check
the emitted names: initial capitals are lowered and collisions renamed.

`verify` takes an importable Go package. For an application with unrelated
third-party imports, the driver can isolate typed declarations of a supported
decision, keeping the original Go function bodies. The isolated program must
still build with only the standard library and embedded go4t runtime. No cgo
or assembly. An eligible extraction does not imply an enumerable domain:
in particular, native times need an application-side comparison fixture.
`--func` is the exact Go name, including private names; `--candidate` defaults
to that spelling. Use the original go4t function name or the exported Go
spelling. For example, if `decide` collides with type `Decide`, both `decide`
and `DecideFn` select the same wrapper. One return value only.

- `--engine finite` (default): Bool, records and tuples by exact exported
  field names, enums by zero-based `int` ordinal, nonrecursive sums by named
  constructor struct and payload. Match the original ABI to §8.7. The domain
  comes from the **candidate**, not extra original enum cases. Use inclusive
  `--ints -3:7` (at most one million values) and repeat `--string` once per
  distinct UTF-8 string for every such leaf. Missing domains are unsupported.
  `--limit` defaults to one million calls per function; zero removes that cap.
- `--engine smt`: put `z3` on PATH. The two build-checked Go sources, including
  the generated wrapper, are translated independently of `extract` and `law`.
  Only total scalar Bool and signed wrapping int64 operations, direct helpers,
  conditionals and supported local bindings are modeled. Division, shifts,
  recursion, global dependencies and foreign operations are not modeled.
  No finite-domain flags. A satisfiable difference is replayed on both Go
  functions; a nonreproducing witness or missing solver is `UNKNOWN`.
- `explore` needs `initial() State`, `step(s State, e Event) State` and
  `safe(s State) Bool` (or `--invariant NAME`). Use immutable comparable
  records, enums, Bool, Int and String. `Event` must be a nullary enum.
  `--states` defaults to 100000 (zero unlimited); `--depth` defaults to -1
  (unlimited); zero checks only the initial state. Ties follow declaration order.
- `--timeout` is a positive Go duration (default `30s`) for each execution
  or solver invocation, excluding compilation. A cut frontier or execution
  limit is `BOUNDED`, not proof. Only `EXHAUSTIVE` and `PROVED` can exit zero;
  [verification contracts](#verification-contracts) additionally require `READY`.
  Reports include `checked`, a reason when applicable, and witness `inputs`,
  `want` / `got` or ordered `events`. `checked` counts completed pairs or
  distinct states, not the number of assignments covered by an SMT proof.

For a failing exploration, save stdout as JSON and use `--replay trace.json`.
A safe replay is `TESTED` (nonzero), never a proof. `--save-test trace_test.go`
writes a new Go regression test only on violation. Put it beside output from
`go4t build --emit-go DIR --package candidate MODEL` in a Go module providing
go4t. It fails on the violating prefix and passes after regeneration with a fix.

## Documentation tests

`go test ./docs ./std` extracts every `go4t` fence from SPEC, tutorial, stdlib,
`docs/laws.md`, the README and `skills/go4t-dev/SKILL.md` and runs the same loader and type checker as
`go4t check`; `go4t error` fences must be rejected.

`selfhost/` is a separately owned in-progress self-hosting compiler and is not
part of the release surface.
