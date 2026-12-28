# Laws: scope and limits

[日本語](laws.ja.md)

## Reading your first law

A client sends a request to create an object, then restarts. **Does restarting
the client cancel the request it already sent?** In our model, no. Let's
write that down, first as a Go test and then as a go4t law.

### 1. Start with a Go test

We keep track of two things: what the client is doing (`Stage`) and what's
in transit (`Wire`). Save this as `restart_test.go` and run
`go test restart_test.go`.

```go
package restart

import "testing"

func TestRestartKeepsCreate(t *testing.T) {
	before := State{Stage: "Waiting", Wire: "Creating"}
	after := restart(before)
	if got, want := after.Wire, "Creating"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

type State struct{ Stage, Wire string }

func restart(s State) State {
	s.Stage = "Idle"
	if s.Wire != "Creating" && s.Wire != "Updating" {
		s.Wire = "Quiet"
	}
	return s
}
```

The test passes for a client that was `Waiting`. What if the client was
already `Idle`? We'd like to make the same claim without choosing a stage.

### 2. Say it as a law

Here's the part to read first. The complete go4t file is in step 9.

```text
law restartKeepsCreate(s State) {
  step(s{wire: Creating}, Restart).wire == Creating
}
```

`restartKeepsCreate` is the name we gave the claim. Read `(s State)` as
“pick **any** value `s` of type `State`.” The law says that if a create
request is in flight, it's still in flight immediately after a restart.

### 3. What does `==` compare?

It's the same question as `got` versus `want` in the Go test:

```text
step(s{wire: Creating}, Restart).wire == Creating
└─────────────────┬─────────────────┘    └───┬──┘
                 got                        want
```

On the left, `step` computes the state after the restart. `.wire` picks out
one field. On the right is the value we expect for that field. We're **not**
asking whether the whole state stayed the same.

### 4. Where does `Creating` come from?

It's a name we chose, not a keyword. Here are the types from the example:

```text
type Wire = Quiet | Creating | Updating | AcceptedReply deriving Eq
type Stage = Idle | Waiting
type State = {stage: Stage, wire: Wire}
type Event = Restart
```

The `|` separates alternatives. A `Wire` can hold no message (`Quiet`),
a create or update request (`Creating` or `Updating`), or a reply to an
accepted write (`AcceptedReply`). `deriving Eq` lets `_request` compare
these values. `Restart` is the only event we need for this example.

### 5. Why does `Creating` appear twice?

The first `Creating` **sets up the input**. The second is **the expected
result**. `s{wire: Creating}` makes a new state, keeping `s.stage` and
replacing just `wire`. It doesn't change `s`. In Go, think of a value copy:

```go
before := s
before.Wire = "Creating"
```

### 6. Work through one example by hand

Take `s = State(Waiting, Quiet)` as a starting value. The fields are
`stage` first, `wire` second. Read the left side from the inside out:

```text
s{wire: Creating}                     → State(Waiting, Creating)
step(s{wire: Creating}, Restart)      → State(Idle, Creating)
step(s{wire: Creating}, Restart).wire → Creating
```

Why did only `stage` change? For a `Restart` event, `step` calls `_restart`.
The first thing `_restart` asks is whether a request is in flight:

```text
func _request(w Wire) Bool {
  w == Creating || w == Updating
}
```

`||` means “or.” Substitute `Creating` for `w` and the first comparison
is already true. So `_restart` returns `s{stage: Idle}`. The client stops
waiting, but the request is still in flight.

### 7. Why does this hold for every input?

Try a few different starting states. The middle column shows what we
actually pass to `step`, **after** setting `wire` to `Creating`.

| Original `s` | Input to `step` | `wire` after restart |
| --- | --- | --- |
| `State(Idle, Quiet)` | `State(Idle, Creating)` | `Creating` |
| `State(Idle, Updating)` | `State(Idle, Creating)` | `Creating` |
| `State(Waiting, Creating)` | `State(Waiting, Creating)` | `Creating` |
| `State(Waiting, AcceptedReply)` | `State(Waiting, Creating)` | `Creating` |

These four examples leave four inputs untested. With two stages and four
wire values, **exhaustive testing** would check all eight starting states.

**The proof doesn't need to enumerate them.** Leave `s` unspecified.
The law replaces `s.wire` with `Creating`, so the original `wire` can't
affect the result. And `_request` never reads `s.stage`, so we don't have
to choose between `Idle` and `Waiting` either. The same calculation works
for every `s`:

```text
Creating == Creating
```

Both sides are the same. That's the whole proof. go4t calls this `refl`
and tries it when you leave out the proof. It proves a property of the model,
not that a real server will accept the request.

### 8. Break the rule and see a counterexample

In a copy of the file below, change the first branch of `_restart` from
`s{stage: Idle}` to `s{stage: Idle, wire: Quiet}`. Run `go4t check restart.gt`
again. Look for these lines:

```text
LHS: Quiet
RHS: Creating
```

`LHS` is what we got; `RHS` is what we wanted. The checker can show
`s = State(Idle, Quiet)` as a counterexample. Why `Quiet`? That's the
original `s`. The law sets `wire` to `Creating` **before** calling `step`,
and the broken restart rule clears it.

### 9. Try the complete example

Save this as `restart.gt` and run `go4t check restart.gt`. It should pass
as written. Then try the change in step 8.

```go4t
package restart

type Wire = Quiet | Creating | Updating | AcceptedReply deriving Eq

type Stage = Idle | Waiting

type State = {stage: Stage, wire: Wire}

type Event = Restart

func _request(w Wire) Bool {
  w == Creating || w == Updating
}

func _restart(s State) State {
  if _request(s.wire) {
    s{stage: Idle}
  } else {
    s{stage: Idle, wire: Quiet}
  }
}

func step(s State, e Event) State {
  match e {
    Restart => _restart(s)
  }
}

law restartKeepsCreate(s State) {
  step(s{wire: Creating}, Restart).wire == Creating
}
```

## What a law is

State an equation once and have `go4t check` verify it for every input, rather
than only selected test cases:

```go4t
package main
law distribute(a Int, b Int, c Int) { (a + b) * c == a * c + b * c }
proof distribute(a, b, c) { refl }
func main() IO[Unit] { ioPure(unit()) }
```

Proved laws use definitional equality, independent of `Eq` instances. Proofs
combine `refl`, constructor `match`, guard `if`, `rewrite` and `induction`.
Only eligible pure, terminating dependencies are admitted to proofs; untrusted
externs are excluded. Float expressions are excluded from proofs, but data types that merely
contain Float (such as `dyn.Value`) are allowed as quantified values. Quantities you
want laws about (money, counts, totals) therefore belong in `Int` units such as
cents; `Float` is for measurements and formatting, and Float sums are genuinely
order-sensitive, so no law could hold for them anyway. `Map` is modelled symbolically, so
`mapLookup(mapInsert(m, k, v), k2)` reduces to a key-equality case split.
Nested updates over a symbolic single-constructor record merge into one update
with later writes winning and fields ordered by declaration index, so
`r{f: a}{f: b}` and `r{f: b}`, and `r{g: c, f: b}` and `r{f: b, g: c}`, share
normal forms; multi-constructor record updates are not merged.
Proved laws generate no runtime code. See
[tutorial §14](tutorial.md#14-laws) for cancellation, the `freshness`
`staleIff` guard law and list induction, and `laws/testdata/placement.gt`,
`refactor_v2.gt` for a Map-based core and a refactoring-equivalence proof.

Parenthesize a conditional used as either equation operand:
`(if c { a } else { b }) == x` or `x == (if c { a } else { b })`.
Without parentheses, the left-hand form is rejected with
`law body must be an equality (lhs == rhs)`; the right-hand form fails with
`expected expression, found "if"`.
A failed `refl` shows the two stuck normal forms and the failing proof branch,
then searches for a counterexample using the original law parameter names.
The normalizer tries 64 edge-case candidates and 64 fixed-seed random candidates,
each bounded by its step limit; no Go toolchain is needed. Alongside standard
values such as `""` and `0`, it tries String and Int literals from the law,
its `requires` clause and the functions they call. For example:

```text
counterexample: a = 9223372036854775807
  LHS: false
  RHS: true
```

This witness refutes `(a + 1 > a) == true`: Int addition wraps. If no candidate
refutes the law, the diagnostic says
`no counterexample in 128 candidates: the law may hold; this proof needs a case split, rewrite or induction`.
That is not proof that the law holds. If a parameter has no generator, it says
`counterexample search skipped: no candidates for <type>`. Float-bearing data,
handles, unsupported map keys and types with no bounded inhabitant are skipped.
Only unequal closed data normal forms produce a witness; residual neutral terms
and fuel exhaustion are discarded. Passing proofs only search for a satisfying
precondition, when they have `requires`; they do not search for counterexamples.

Diagnostic terms use source variable names, adding `#n` only for a real name
collision within the diagnostic. Polynomials print as `now - at` or
`2 * a - b + 1`. Comparisons keep their canonical orientation but omit redundant
outer parentheses; `stuck on:` uses the same spelling as `LHS:` and `RHS:`.

What laws cover: first-order data (ADTs, records, `List`, `Option`, `Result`,
`Map`), "every other field is arbitrary" invariants via `o{field: v}`, gate
order, early return, idempotence, branch coverage, structural induction
(including std `filter`/`head`/`append` and the owner-checked structural models
for `length`, `sum`, `product`, `count`, `reverse`, `zipWith`, `unzip`,
`partition`, `flatten`, `intercalate`, `init`, `span`, `findIndex`, `indexed`),
equivalence of two `decide`s, and conditional equations with `requires`.
What they do not: `Set`/`Array`, reasoning about string contents, unrestricted
ordered arithmetic, automatic accumulator generalization for other folds, and
equality of two symbolic maps. Proof length grows with the number of branches; that is the
specification's complexity, not the prover's.

## Writing less

`proof { auto }` tries normalization, already checked local lemmas on
type-compatible consecutive parameters, Boolean splits and constructor
cases. It cannot invent a value for an opaque Go handle. If the entire
proof is `auto`, a stuck scalar equation can also use an installed `z3`;
nested tactics and exhausted searches do not take that path. See
[what is trusted](laws-trust.md) and the [Go sidecar](../examples/direct-go/check.gt).
Omitting a proof still means `refl`, not `auto`.

- A law with no proof is checked by `refl`. `} proof { tactic }` after the body
  is an inline proof; the separate `proof name(x, y) { … }` form still exists.
- Several `requires` clauses, one per line, mean their conjunction in order.
- A body that is a Bool expression (`{ a + 1 > a }`) states that it is `true`.
  `a && b == b && a` is rejected as ambiguous: `==` binds tighter than `&&`.
- `absurd` closes a case that the assumptions rule out; `match e` splits on any
  expression, `match c` with no arms closes every case, and arms may list
  alternatives (`Held | Done => absurd`).
- `law name[A](xs List[A])` quantifies over a type. Type parameters take no
  class constraints, so a value of type `A` can only be moved around.

What a proved law rests on — the normalizer, the termination and taint
checks, the extern whitelist, the `std/map` and `std/list` models — and how
that base is tested against the real runtime on every CI run is in
[laws-trust.md](laws-trust.md).

## Preconditions and order

```go4t
package main
law successor(a Int) requires a < 9223372036854775807 {
  (a + 1 > a) == true
}
proof successor(a) { refl }
func main() IO[Unit] { ioPure(unit()) }
```

`requires` is contextual, not a reserved word. Its Bool expression obeys the
same purity, termination, Float and first-order restrictions as the law sides.
The proof assumes it true, splitting top-level `&&` conjuncts. Rewriting a
conditional law (including an induction hypothesis) requires its instantiated
precondition to normalize to `true`. Preconditions generate no runtime checks,
and `sample` on a law with `requires` is rejected.

A reusable range can be an ordinary Bool function, for example
`func inRange(t Int, at Int, now Int) Bool { 0 <= t && t <= 1000 && 0 <= at && at <= now && now <= 2000 }`.
Write `requires inRange(t, at, now)` on each law: unfolding exposes the same
conjuncts as writing the range inline.

Conjuncts are checked and assumed in order before any tactic. A provably false
one rejects the law at its `requires` expression:

```text
law <name>: requires can never hold: <conjunct> is false given the conditions before it
```

For the first conjunct, or a whole precondition already false, the message ends
at `is false`. Impossible `if`/`match` proof branches are not subject to this check.
The check is incomplete: it does not detect `0 <= a && a <= 10 && a * 2 == 21`.
The candidate prefix includes the normalized precondition's Int and String
literals and the Int neighbors without overflowing. If no candidate satisfies
`requires`, a failed proof ends with
`no arguments satisfying requires were found in 128 candidates: no counterexample could be tried`.
A proof that succeeds instead reports:

```text
warning: law <name>: no arguments satisfying requires were found in 128 candidates; the law may say nothing
```

The warning does not change the exit status: a bounded search can miss a narrow
but satisfiable range. An unsupported parameter type means zero candidates
were tried. Both CLI and editor diagnostics report the warning.

Total-order closure treats normalized Int/String terms as opaque atoms:
`a < b && b < c` establishes `a < c`, even if those terms contain wrapping
arithmetic. It does not relate `a + 1` to `a`.

For Int arithmetic, literal bounds derived from those facts feed
arbitrary-precision interval analysis. Only if both operands, their exact
polynomial difference and intermediate monomials fit int64 does a comparison
become `0 ⋈ (q - p)`. Constant differences decide; a linear goal may also be
one or two assumed nonnegative polynomials plus a nonnegative constant.
Strictness requires a strict summand or a positive constant; the symmetric
rule refutes comparisons. This is a bounded fragment, not a general solver:
no nonlinear decision, `/`/`%` reasoning, or String arithmetic.
Without a wrap-free range, `a + 1 > a` stays unproved and
`now >= at + t` need not equal `now - at >= t`. See
[`requires_ttl.gt`](../laws/testdata/requires_ttl.gt) for an elapsed-time TTL law.

## Structural induction

`induction xs` splits a quantified data value into every constructor case.
Each field of the same instantiated data type supplies a self-rewrite on that
structurally smaller argument; the remaining law arguments stay unchanged.
The bare form finishes each arm with `refl`. Explicit arms let a proof continue:

```text
proof appNil(xs) {
  induction xs {
    Nil => refl
    Cons(head, tail) => refl
  }
}
```

This is sugar for constructor `match` plus the existing structural `rewrite`,
not stronger recursion reasoning. The same descent, argument-order and
left-to-right rewrite checks apply. Library `length` now normalizes structurally,
so `length(append(xs, ys)) == length(xs) + length(ys)` proves directly by
`induction xs`. The models replace runtime unfolding only for declarations
owned by `std/list`; runtime implementations and callback eligibility are
unchanged. Other accumulator lemmas still need explicit generalization and
rewrites. [ADR 0014](adr/0014-structural-models-for-std-list.md) records the
equations, wraparound reasoning and exclusions.

## Sampled laws: tested, not proved

An equation using a pure extern outside the prover's trusted fragment can keep
its law declaration and use `proof name(args) { sample(N) }`. `N` is an Int
literal in 1..100000; `sample` must be the whole proof body. `go4t check`
type-checks it and validates its generators without normalization, then prints:

```text
file.gt:line:column: law name: tested by go4t test (sample N), not proved
```

The notice does not fail the check. `go4t test` runs the sampled laws, including
imported ones, alongside ordinary test functions. It generates N reproducible
random assignments, with a fixed edge-case prefix, and reports the first
counterexample using each binding's custom `Debug` when available, otherwise a
structural display. Set `GO4T_SAMPLE_SEED` to an Int to change the random seed;
a counterexample includes its seed and sample index.

Generators support Int extremes, Float NaN/signed-zero/infinities and random
bits, Bool, Unit, empty and short strings, tuples and constructor-recursive data
including lists, and maps built through `std/map.mapFromList`. Constructor depth
is bounded at four. Every parameter requires a usable generator;
map keys require `Ord`. Functions, IO values, handles and types with no
bounded inhabitant are rejected. The result requires `Eq`; a direct Float
result compares bits instead, so equal NaN payloads agree and signed zeros differ.

Sampling an equation whose dependencies are all law-eligible is rejected:
prove it instead. A sampled law cannot be used by `rewrite`. Sampling neither
widens the trusted fragment nor proves termination; divergent or failing
externs have ordinary test execution risks. `build`, `run` and `eval` do not run
samples. See [ADR 0007](adr/0007-sampled-laws.md).
