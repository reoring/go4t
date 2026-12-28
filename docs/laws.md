# Laws: scope and limits

[日本語](laws.ja.md)

## Reading your first law

A client sends a request to create an object, then restarts. **Does restarting
the client cancel the request it already sent?** In our model, no. Let's
write that down, first as a Go test and then as a go4t law.

### 1. Start with a Go test

`Stage` tells us whether the client is waiting for a reply (`Waiting`) or
not (`Idle`). `Wire` tells us what's in transit. For example, `Creating`
means a create request is on its way to the server.

Go tests often call the result they **got** `got` and the result they
**want** `want`. The test fails if they differ (`got != want`).
Save this as `restart_test.go` and run `go test restart_test.go`.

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

A **law** is a claim we ask go4t to prove. `step` is our function for
computing the next state when an event such as `Restart` happens.
Here's the claim on its own. The complete go4t file is in step 9.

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

The checker names the two sides by their position around `==`:

- **LHS** (left-hand side): here, `.wire` picks out the value we got after
  the restart.
- **RHS** (right-hand side): here, `Creating` is the value we wanted.

We're **not** asking whether the whole state stayed the same. And `got`
and `want` are just the roles we chose here. A law can compare two
calculations, too.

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
accepted write (`AcceptedReply`). Each name, such as `Creating`, is a
**constructor**: it gives us a value of that type. `deriving Eq` asks go4t
to generate the equality comparison for `Wire` values used inside functions.

`State` is a **record**, like a Go struct. Read `wire: Wire` as “the field
named `wire` has type `Wire`.” `Restart` is the only event in this model.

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

Why did only `stage` change? In `step`, `match e` selects a branch for the
event `e`, much like a Go `switch`. Read `Restart => _restart(s)` as “if
the event is `Restart`, return `_restart(s)`.”

The leading `_` marks a helper private to this module. `_restart` calls
`_request` to ask whether a request is in flight. `w Wire` names the input
and its type. `Bool` is the result type: either `true` or `false`.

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

Both sides are the same. That's the whole proof. The idea that a value
equals itself is called **reflexivity**, hence `refl`. If you omit the
proof, go4t uses `refl`: it simplifies both sides and checks that they
match. This proves a property of the model, not that a real server will
accept the request.

### 8. Break the rule and see a counterexample

A **counterexample** is one input that makes the claim false. In a copy
of the file below, change the first branch of `_restart` from
`s{stage: Idle}` to `s{stage: Idle, wire: Quiet}`. Run `go4t check restart.gt`
again. Here's one counterexample, followed by the values on the left
(`LHS`) and right (`RHS`) of `==`:

```text
counterexample: s = State(Idle, Quiet)
  LHS: Quiet
  RHS: Creating
```

Why does the input say `Quiet`? That's the original `s`. The law sets
`wire` to `Creating` **before** calling `step`. The broken restart rule
clears it, so we got `Quiet` instead of `Creating`.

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

## Which statements choose the answer?

In an ordinary program, `law` checks a function you wrote. In a `synth`
input, `law` and named `rules` rows **define** the missing function.
Use `invariant` for a requirement that must not influence that choice.
Its proof cannot use another invariant as a lemma. A missing proof is
generated; an explicit one must pass as written.

For example, “never publish after revocation” would also hold for a service
that never publishes. Pair it with a positive requirement stating when
publication must be selected. [Try both kinds of check](law-first.md#check-a-requirement-without-defining-the-answer).
A [permission predicate or tuple of calls](cli.md#plan-a-decision-and-check-independent-requirements)
can also relate decisions under different observations. Neither form proves
that a service eventually publishes.
`explore --invariant` instead checks a property over reachable model states.

## What a law is

A law can also compare two ways of computing the same result. Below, `Int`
is a signed 64-bit integer. `law` states the claim; `proof` tells go4t how
to check it. The last line is just an empty program: `IO[Unit]` describes
an action with no useful result, and `ioPure(unit())` returns without doing
anything. You don't need `main` to check a law.

```go4t
package main
law distribute(a Int, b Int, c Int) { (a + b) * c == a * c + b * c }
proof distribute(a, b, c) { refl }
func main() IO[Unit] { ioPure(unit()) }
```

The checker simplifies each side as far as its rules allow. This process
is **normalization**; the resulting expression is a **normal form**.
If the forms match, the two sides are **definitionally equal**. The outer
`==` in a law uses this rule, not the `Eq` comparison a function would run.

A **tactic** is one instruction in a proof. If `refl` alone isn't enough,
`match` splits the proof by constructor and `if` by whether a condition
is true or false. `rewrite` replaces one side of a proved equation with
the other, from left to right. `induction` lets you use the claim for
smaller pieces of the input, such as the tail of a list.

Functions used in proofs must be pure (no side effects) and terminate
(finish for every input). An `extern` names a Go function implemented
outside go4t. Only explicitly trusted externs are eligible. Proofs exclude
floating-point (`Float`) expressions but can take a value whose type merely
contains a `Float`, such as `dyn.Value`. Use `Int` units such as cents for
exact totals: changing the order of floating-point additions can change
the result.

The checker can reason about a key-value map (`Map`) without knowing its
contents. For example, looking up `k2` after inserting `v` at `k` in
`mapLookup(mapInsert(m, k, v), k2)` splits the proof on whether `k == k2`.
Nested updates over a symbolic single-constructor record merge into one update
with later writes winning and fields ordered by declaration index, so
`r{f: a}{f: b}` and `r{f: b}`, and `r{g: c, f: b}` and `r{f: b, g: c}`, share
normal forms; multi-constructor record updates are not merged.
Proved laws generate no runtime code. See
[tutorial §14](tutorial.md#14-laws) for cancellation, the `staleIff` law
about expiry and induction on lists. `laws/testdata/placement.gt` and
`refactor_v2.gt` show how to reason about maps and prove that a refactoring
preserves the result.

Parenthesize a conditional used as either equation operand:
`(if c { a } else { b }) == x` or `x == (if c { a } else { b })`.
Without parentheses, the left-hand form is rejected with
`law body must be an equality (lhs == rhs)`; the right-hand form fails with
`expected expression, found "if"`.

If `refl` fails, go4t shows both normal forms and the proof branch that
failed. `stuck on:` identifies an expression it couldn't simplify further;
`differs at:` shows the first mismatch. Neither alone proves the law false.

The checker then tries to find a counterexample. It tries up to 64 edge
cases and 64 reproducible random inputs, with a step limit for each input.
This runs without the Go toolchain. Alongside values such as `""` and `0`,
it tries strings and integers written in the law, its precondition
(`requires`, a restriction on the inputs), and the functions they call.
For example, consider the claim `(a + 1 > a) == true`:

```text
counterexample: a = 9223372036854775807
  LHS: false
  RHS: true
```

This input refutes the claim: adding one to the largest `Int` wraps
around to the smallest `Int`. If no candidate
refutes the law, the diagnostic says
`no counterexample in 128 candidates: the law may hold; this proof needs a case split, rewrite or induction`.
That is not proof that the law holds. A **generator** supplies concrete
inputs of a given type. If it can't supply any, the checker reports
`counterexample search skipped: no candidates for <type>`. It skips data
containing floats, opaque handles (Go values it can't inspect), unsupported
map keys and types it can't construct within the depth limit.
Only two different concrete results count as a counterexample. Unresolved
expressions and calculations that hit the step limit don't count. After a
successful proof, the only input search is for an example satisfying
`requires`, if present.

Diagnostic terms use source variable names, adding `#n` only for a real name
collision within the diagnostic. Polynomials print as `now - at` or
`2 * a - b + 1`. Comparisons keep their canonical orientation but omit redundant
outer parentheses; `stuck on:` uses the same spelling as `LHS:` and `RHS:`.

**What laws cover:** data without function values, including algebraic data
types (ADTs) built from alternatives like `Wire` or fields like `State`,
as well as `List`, `Option`, `Result` and `Map`. You can prove that a
property always holds (an invariant) while leaving other fields arbitrary
with `o{field: v}`. Other uses include checking the order of decisions,
early returns, idempotence (repeating an operation has the same effect as
doing it once), branch coverage, equivalence of two decision functions and
conditional equations with `requires`.

Structural induction works with the standard library's `filter`, `head`
and `append`. The checker also knows structural rules for `length`, `sum`,
`product`, `count`, `reverse`, `zipWith`, `unzip`, `partition`, `flatten`,
`intercalate`, `init`, `span`, `findIndex` and `indexed`. These rules apply
only to the standard library (`std`), not to functions with the same names
in your code.

**What laws don't cover:** `Set`/`Array`, reasoning about string contents,
unrestricted arithmetic comparisons, or equality of two maps with unknown
contents. For other folds (functions that carry a running result through
a collection), the checker doesn't automatically generalize the proof to
every starting value of that running result.

## Writing less

`proof { auto }` asks go4t to try simplifying, applying local lemmas
(previously proved laws) to consecutive parameters of matching types,
and splitting on Boolean values or constructors. It cannot invent a value
for an opaque Go handle. If the entire proof is `auto`, a remaining
Boolean or integer equation may also go to Z3, an optional solver
installed as `z3`. Nested tactics and exhausted searches do not take
that path. See
[what is trusted](laws-trust.md) and the [example of laws kept alongside
their Go implementation](../examples/direct-go/check.gt).
Omitting a proof still means `refl`, not `auto`.

- A law with no proof is checked by `refl`. `} proof { tactic }` after the body
  is an inline proof; the separate `proof name(x, y) { … }` form still exists.
- Several `requires` clauses, one per line, must all hold in order, just
  like conditions joined with `&&` (“and”).
- A body that is a Bool expression (`{ a + 1 > a }`) states that it is `true`.
  `a && b == b && a` is rejected as ambiguous: `==` binds tighter than `&&`.
- `absurd` closes a case that the assumptions rule out; `match e` splits on any
  expression, `match c` with no arms closes every case, and arms may list
  alternatives (`Held | Done => absurd`).
- In `law name[A](xs List[A])`, `A` stands for **any** element type.
  The proof can rearrange elements but can't assume it can compare them.

[What “proved” rests on](laws-trust.md) explains how go4t checks that
functions terminate, rejects dependencies on unsupported operations and
tests its proof rules against the running program.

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
The proof assumes each condition joined by a top-level `&&` (each
**conjunct**) in turn. To use a conditional law in `rewrite`, the checker
must establish its precondition for the arguments used. This also applies
when reusing the law on a smaller input during induction. Preconditions
generate no runtime checks. `sample(N)` tests a law on `N` generated inputs
instead of proving it; it can't be combined with `requires`.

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

For a flat Boolean record, a conjunction of fields or negated fields gives
a binding directly: set the required bits and try the remaining fields as
false. The checker evaluates the original guard on this binding, including
guards named by synthesis helpers. A witness is not a proof of the law.

The warning does not change the exit status: a bounded search can miss a narrow
but satisfiable range. An unsupported parameter type means zero candidates
were tried. The warning appears both on the command line and in the editor.

The checker first uses just the order of integers or strings, without
looking inside the expressions:
`a < b && b < c` establishes `a < c`, even if those terms contain wrapping
arithmetic. It does not relate `a + 1` to `a`.

For Int arithmetic, literal bounds derived from those facts feed
arbitrary-precision interval analysis. Only if both operands, their exact
polynomial difference and intermediate monomials fit int64 does a comparison
become `0 ⋈ (q - p)`. Here `⋈` stands for the comparison operator:
for example, `p < q` becomes `0 < q - p`. Constant differences decide
the comparison; a linear goal may also be
one or two assumed nonnegative polynomials plus a nonnegative constant.
Strictness requires a strict summand or a positive constant; the symmetric
rule refutes comparisons. This is a bounded fragment, not a general solver:
no nonlinear decision, `/`/`%` reasoning, or String arithmetic.
Without a wrap-free range, `a + 1 > a` stays unproved and
`now >= at + t` need not equal `now - at >= t`. See
[`requires_ttl.gt`](../laws/testdata/requires_ttl.gt) for a law about
time to live (TTL), the interval before an item expires.

## Structural induction

For a list `xs`, first prove the claim for the empty list (`Nil`). Then
prove it for a first element and the rest of the list (`Cons(head, tail)`),
assuming it already holds for `tail`. That's **structural induction**.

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

This is shorthand for `match` followed by `rewrite` on smaller inputs.
It doesn't change which recursive calls are allowed, the required argument
order or the left-to-right direction of a rewrite. The checker knows how
the library's `length` function behaves on `Nil` and `Cons`,
so `length(append(xs, ys)) == length(xs) + length(ys)` proves directly by
`induction xs`. The models replace runtime unfolding only for declarations
owned by `std/list`; runtime implementations and callback eligibility are
unchanged. Other accumulator lemmas still need explicit generalization and
rewrites. [Architecture decision record 0014](adr/0014-structural-models-for-std-list.md) records the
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
counterexample using `Debug` (the type's own display format) when available,
otherwise a structural display. Set `GO4T_SAMPLE_SEED` to an `Int` to choose
a different repeatable sequence of inputs;
a counterexample includes its seed and sample index.

Generators support extreme `Int` values, floating-point values (including
NaN, “not a number,” signed zeros, infinities and random bit patterns),
`Bool`, `Unit`, empty and short strings, tuples and recursive data such as
lists, and maps built through `std/map.mapFromList`. Constructor depth
is bounded at four. Every parameter requires a usable generator;
map keys require `Ord`, which defines how to order them. Functions, `IO`
values, handles and types with no value within the depth limit are
rejected. The result requires `Eq`; a direct `Float`
result compares bits instead, so equal NaN payloads agree and signed zeros differ.

Sampling an equation whose dependencies are all law-eligible is rejected:
prove it instead. A sampled law cannot be used by `rewrite`. Sampling neither
widens the trusted fragment nor proves termination; divergent or failing
externs have ordinary test execution risks. `build`, `run` and `eval` do not run
samples. See [ADR 0007](adr/0007-sampled-laws.md).
