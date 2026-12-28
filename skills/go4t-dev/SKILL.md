---
name: go4t-dev
description: Write, check and embed go4t (.gt) programs. Use for laws and proofs, synth with grouped rules, native Go replacements and comparison, controller generation, Go exports and check diagnostics. For compiler changes follow CONTRIBUTING.md.
---

# go4t development

**Draft the laws before the implementation.** Include a successful action,
a denial and what happens when several conditions hold at once. Ask which
input facts carry authority and which actor can still refuse an operation.
A proof covers the stated pure decision for every input satisfying its
guards, not the truth of the requirements, a sampled law or actual I/O.

Source of truth: the go4t repository this file ships in. Read before guessing
syntax: `docs/tutorial.md`, `docs/laws.md`, `docs/go-interop.md`,
`docs/cli.md`, `SPEC.md` (§8.3 bindings, §8.7 exported Go API), and
`docs/stdlib.md` for library names. Use the checkout's CLI, not an assumed
release: see [From laws to Go](../../docs/law-first.md). Where this file
and `SPEC.md` differ, `SPEC.md` wins.

## Choose the input before generating

| Starting point | Route |
| --- | --- |
| An existing Go function | `go4t analyze ./...` then `go4t check` with a verified Go import and laws. Extraction alone is not proof. |
| A missing finite decision | Write one `synth func` signature and equations. Let `synth` derive the body and missing proofs. |
| A proposed replacement for a pure Go function | Use `synth --against` to keep private types and compare both functions. Do not replace code just to verify it. |
| A supported Kubernetes profile | Use `controller` with the existing Go API fields and local intent laws. Do not add a `synth func` signature. |
| Other decisions, recursive data or arithmetic | Write an ordinary pure function and laws, as below. |

### Finite synthesis

Use `Bool` and local nullary enums, or one flat record of them. The result
must be a scalar. A record law passes the entire record binder to the target;
use direct fields for signed Boolean guards and a literal, constructor or
compatible field on the right. Keep this one-file input free of imports.

```text
package gate
type Facts = { enabled: Bool, approved: Bool }
synth func allow(f Facts) Bool
law disabled(o Facts) requires !o.enabled { allow(o) == false }
law active(o Facts) requires o.enabled { allow(o) == o.approved }
```

```sh
go4t synth rules.gt -o generated/gate.gt &&
go4t check generated/gate.gt &&
go4t build --emit-go core --package gate generated/gate.gt
```

- Check the **output**, not the unresolved signature. Never hand-edit generated
  code. On failure stop: a previous output can remain on disk.
- `UNDERSPECIFIED`: show the input and both answers. Resolve the missing rule
  from owner intent; never choose a silent default. `CONFLICT`: reconcile both
  laws at the witness; reordering cannot help. `UNSUPPORTED` and `UNKNOWN`
  are not contradictions or proof. Do not weaken guards to force success.
- Exercise the exported Go function against independent expected results.
  Remove one law in a scratch copy and require the specific gap or conflict.

### Grouped laws and native Go (v0.3.0)

Use `rules` to share a record binder and `when` to add a precondition
to every nested row. Each named row becomes a law, not an ordered branch.
Overlaps must agree; no default fills a gap. For the gate above, replace
the two laws with:

```text
rules allow(o Facts) {
  disabled: !o.enabled => false
  when o.enabled {
    pending: !o.approved => false
    accepted: o.approved => true
  }
}
```

Native mode targets a pure package function with one argument and one
result. Each stage takes a flat Boolean record. Use `//go4t:fact` for
projections from `x`, `//go4t:yield` for results by name, and optionally
`//go4t:stage` and `//go4t:from` for one upstream Boolean decision.
Run only on trusted code in the invoking Go module: initialization runs
too. From this checkout with the matching CLI:

```sh
fixture=cmd/go4t/testdata/retirement
out=$(mktemp -d)
go4t synth "$fixture/retirement.gt" --against "$fixture" --func decide \
  --domain "$fixture/domain.json" --emit-go "$out/review" &&
go4t check "$out/review/stage0.gt" &&
go4t check "$out/review/stage1.gt"
```

Review `candidate.go` and `evidence.json` before any replacement. Require
`EXHAUSTIVE` for the declared inputs. Report each finite core separately
from the Go comparisons, including `uncovered` rows. The example checks
4 and 512 core rows and 1,152 snapshots, not arbitrary strings. Follow
[the negative example](../../docs/law-first.md#catch-a-wrong-law) to verify
that consistent but wrong rules produce `COUNTEREXAMPLE` and no output
directory. Keep the original tests and measure allocations per path.

### Controller generation

Start from `controller/example/policies/{message,web}/policy.gt` and the
typed APIs in `controller/example/api/`. Use the application module's pinned
toolchain, compiler and `github.com/reoring/go4t/controller` library.
The recipe supplies the signature, planner and mandatory laws. Only `intent`
is synthesized. Application code supplies the schema, scheme, manager,
permissions and field bindings.

```sh
cd controller &&
go generate ./example ./finalizer &&
go run github.com/reoring/go4t/cmd/go4t check example/web/policy.gt &&
go test ./example -run '^TestWeb' &&
go run github.com/reoring/go4t/cmd/go4t explore example/model --invariant safe
```

Check UID replacement, generation, read failure, lost replies and a quiet
steady pass. Name what wakes a wait. A child version check cannot enforce
another object's current approval. `explore` covers only the declared
model; replay is not exhaustive. Report envtest and disposable Kind runs
separately from the cluster-free command. See `docs/cli.md` for the
opt-in finalizer and receiver-side epoch and deadline checks.

## Default shape: decide in go4t, read and write in Go

Use this unless the user asks otherwise.

| Part | Language | Why |
| --- | --- | --- |
| `decide(observed) action` and its laws | go4t | exhaustiveness, purity and laws all apply here |
| observe (read APIs), apply (write), watches, client setup | Go | no law reaches I/O; unstructured Kubernetes objects in go4t become nested `dyn.Map(map.mapFromList([...]))`, which is harder to read than Go |
| simulation or envtest of the loop | Go tests | checks what laws cannot see: what the world actually does |

Templates: `examples/go-decision-template` (smallest),
`examples/node-drain-controller`, `examples/attachment-repair-controller`.
Writing observe/apply in go4t is supported (`examples/approval-controller`,
`examples/node-drain-shell`); choose it only when asked. `docs/go-interop.md`
compares the three shapes.

## Workflow

1. **Use records for independent facts and sums for alternatives.** One constructor
   per situation the decision distinguishes. Use named payloads
   (`Held{owner: String}`), which become named Go fields; positional payloads
   become `F0`, `F1`.
2. **Return exactly one action per step.** A level-triggered controller keeps no
   state: it resumes from the observation alone. Make `Wait` name what it waits
   for (`Wait{on: Blocker}`).
3. **Write `decide` as one `match`** with the terminal and irreversible states
   first.
4. **State the laws** (see below), run `go4t check`, add proofs where `refl` is
   not enough.
5. **Emit Go and call it** from the shell; write the Go tests.
6. **Mutate.** Break `decide` in a temp copy, one edit per invariant, and confirm
   a law rejects each. Distinguish a missing law from an equivalent or
   unreachable mutation. A compiler error is not a behavioral counterexample.

## Commands

In a Go module that requires go4t, run the compiler with
`go run github.com/reoring/go4t/cmd/go4t`; in a checkout of this repository,
`go build ./cmd/go4t`. Below, `go4t` stands for either.

```sh
go4t check DIR                                   # types, exhaustiveness, laws
go4t fmt -w DIR                                  # canonical format
go4t build --emit-go _gen --package NAME DIR     # Go sources for a library
go4t eval 'debug(decide("a", Observed(true, NoLease, 0)))' DIR   # prints Acquire; needs deriving Debug
```

- **Run `check` explicitly.** `synth` and `controller` check their emitted
  policies. `build`, `run`, `test` and `eval` do not discharge proof obligations.
  Check the owning package, regenerate it and check for generated-output drift.
- A library package needs no `main`. `run`, `build -o` and `--emit-go` with the
  default package `main` do.
- A directory is one package; pass the directory, not one file, when it has
  several `.gt` files.
- In a Go module, pin the compiler through `go.mod` and generate with
  `//go:generate go run github.com/reoring/go4t/cmd/go4t build --emit-go _gen --package NAME DIR`.
- `go:` imports need the build module's `go.mod` to require the Go package.
- Emission is pruned to what the program reaches and is deterministic.

## A complete decision file

This file passes `go4t check` and is in `go4t fmt` form.

```go4t
package gate

// What one reconcile saw. Sums, not a value plus a flag.
type Lease = NoLease | Held{owner: String, expiresAt: Int} deriving Eq, Debug

type Observed = Observed{wanted: Bool, lease: Lease, now: Int} deriving Eq, Debug

type Blocker = OtherOwner deriving Eq, Debug

type Action = Acquire | Renew | Release | Wait{on: Blocker} | Done deriving Eq, Debug

func decide(self String, o Observed) Action {
  match o.lease {
    | NoLease => if o.wanted {
      Acquire
    } else {
      Done
    }
    | Held(owner, expiresAt) if owner != self => if o.wanted && o.now >= expiresAt {
      Acquire
    } else if o.wanted {
      Wait(OtherOwner)
    } else {
      Done
    }
    | Held(_, _) => if o.wanted {
      Renew
    } else {
      Release
    }
  }
}

func _takes(a Action) Bool {
  match a {
    Acquire => true
    Renew | Release | Wait(_) | Done => false
  }
}

// Never take a lease another owner still holds.
law neverStealsLiveLease(self String, other String, exp Int, o Observed)
  requires other != self
  requires o.now < exp
{
  _takes(decide(self, o{lease: Held(other, exp)})) == false
} proof {
  if o.wanted {
    refl
  } else {
    refl
  }
}

// Not wanted: never acquire or renew, whatever else is observed.
law unwantedNeverHolds(self String, o Observed) {
  match decide(self, o{wanted: false}) {
    Acquire | Renew => false
    _ => true
  }
} proof {
  match o.lease {
    NoLease => refl
    | Held(owner, expiresAt) => if owner != self {
      refl
    } else {
      refl
    }
  }
}
```

Syntax shown and verified: sum and record types with `deriving`; a named-field
constructor is built and matched positionally (`Held(owner, expiresAt)`,
`Wait(OtherOwner)`) and read with `.field`; match guards (`if`), alternatives
(`A | B =>`) and `_`; record update `o{field: v}`; a `_`-prefixed function is
private (not exported to Go); a law body that is a Bool expression states that
it is `true`; `requires` clauses, one per line; inline `} proof { … }`.
Time, randomness and API results arrive as values (`now: Int`); `decide` never
reads a clock.

## Writing laws

- **Quantify over the whole observation and pin only the relevant field:**
  `decide(o{record: Decided(d)})` says "whatever else is observed".
- **Write one general contract law plus focused laws.** The general law says
  every chosen action is permitted in that observation (a private
  `_permitted(o, a) Bool`); focused laws pin one invariant each ("decided never
  aborts", "a lagging stream blocks the decision"). When a refactor breaks a
  proof, the focused laws tell a real violation from a proof that only needs
  repair.
- **Irreversibility, ordering, idempotence, progress** are the properties worth
  a law in a controller: once committed never roll back; effect B only after
  acknowledgement A; never repeat an effect already observed; `Wait` only when
  a named external prerequisite is unmet.
- A law is not a test of I/O. Whether an abort really released a hold, or a
  router really loaded a revision, belongs to the Go tests.
- Keep law quantities in `Int`. Float expressions are excluded from proofs.
- `Int` wraps: `a + 1 > a` is false at the maximum. State the range with
  `requires` instead of hiding it.

## Reading `go4t check` failures

| Output | Meaning | Action |
| --- | --- | --- |
| `non-exhaustive match; missing: (…)` | a case is unhandled | add the case; do not add `_ =>` to silence it in `decide` |
| `stuck normal forms differ` with `counterexample: x = …` | the law is false for that input (evaluated, real) | fix `decide` or the law |
| `… no counterexample in 128 candidates: the law may hold; this proof needs a case split, rewrite or induction` | **neither proved nor refuted** | read `stuck on:`; split on the condition or constructor that blocks reduction |
| `no proof was written for this law; it was checked by refl` | the automatic attempt failed | add `} proof { … }` |
| `requires can never hold` / `no arguments satisfying requires were found` | the precondition is unsatisfiable or untested | fix `requires`; the law may say nothing |
| `law body must be an equality` / `expected expression, found "if"` | unparenthesized `if` beside `==` | write `(if c { a } else { b }) == x` |

Proof tactics: `refl`, `match e { A => refl | B(x) => … }` (constructor split),
`if cond { … } else { … }` (guard split), `absurd` for a case the assumptions
rule out, `rewrite`, `induction` (see `docs/laws.md`, tutorial §13). Split on
what `stuck on:` shows first: usually the same field or condition `decide`
branches on, in the same order. Proofs follow the branch structure of the code,
so restructuring `decide` can require rewriting a proof whose law still holds.
Budget for it: the contract and its proofs usually take longer than `decide`.

Never weaken or delete a law to get `check` green. If it cannot be proved,
report the exact output.

## The Go side

Mapping (SPEC §8.7; confirm in the emitted `go4t_export.go`, whose comments
show how to construct each type):

| go4t | Go |
| --- | --- |
| exported `func decide` | `Decide`; a function colliding with a type name gets `Fn` |
| `_helper` | not exported |
| sum type `Action` | interface `Action` + one struct per constructor: `ActionWait{On: …}` |
| sum with only nullary constructors | constants: `BlockerOtherOwner` |
| named payload / positional payload | named field / `F0`, `F1` |
| `Int`, `String`, `Bool` | `int64`, `string`, `bool` |
| `IO[T]` | `func(context.Context) (T, error)` |

```go
switch a := gate.Decide(self, observed).(type) {
case gate.ActionAcquire:
    // perform the effect in Go
case gate.ActionWait:
    _ = a.On
}
```

Keep the projection from Go's nil/zero conventions into the sum in one Go
function, and test it in Go. Never pass a sentinel (`-1`, `""`) across the
boundary; use `Option` or a constructor.

Go tests to pair with the laws: the happy-path action trace; crash at every
step and resume from observation; a world-level safety oracle asserted at
every step; a fixed-seed randomized schedule. The laws prove the decision; the
oracle checks the system property (for example "one writer") that the decision
alone does not establish.

## Report

State separately: synthesis outcome and domain, `go4t check` result (laws proved, hand-written proofs),
emitted package builds, Go tests, mutation results, and what the model does not
cover. A passing `check` proves the decision, not the system.
