# go4t — Go for types

[日本語](README.ja.md)

<p align="center">
  <img src="docs/gopher-proof.svg" width="520" alt="The Go Gopher finishing a proof on a blackboard: if A implies B and B implies C, then A implies C.">
</p>

**Let AI draft the laws. Let the compiler derive the implementation.**

go4t can turn rules for a finite decision into a function, check a proof
against the original rules, and compile it to Go. You can also
[check an existing Go function](#check-one-go-function) without adding a
runtime dependency. Neither path needs an AI service.

**New in v0.18.0:** [derive and recheck an integer function](docs/cli.md#publish-and-recheck-a-scalar-bundle)
with Z3, or [resolve an incomplete history model](docs/cli.md#resolve-an-incomplete-history-model)
and [compare two versions](docs/cli.md#compare-history-machines) without a solver.
You can also [observe and amplify existing Go tests](docs/cli.md#observe-and-amplify-go-tests)
with the experimental fake-client tools.

## Start with the laws

Suppose you ask a coding agent when a release may go out. It gives you
three sensible rules: don't publish if the release isn't ready, permission
was revoked, or nobody confirmed it. **A function that always returns
`false` satisfies all three.** What's missing?

Save this as `rules.gt`. The last law supplies the positive case.
There is no function body and no hand-written proof.

```text
package publish

synth func canPublish(ready Bool, revoked Bool, confirmed Bool) Bool

law notReady(v Bool, c Bool) { canPublish(false, v, c) == false }
law revoked(r Bool, c Bool) { canPublish(r, true, c) == false }
law unconfirmed(r Bool, v Bool) { canPublish(r, v, false) == false }
law publishWhenReady() { canPublish(true, false, true) == true }
```

From a checkout of `v0.18.0` with Go 1.22 or newer:

```sh
go build -o ./go4t ./cmd/go4t
./go4t synth rules.gt -o generated/publish.gt
./go4t check generated/publish.gt
./go4t eval 'canPublish(true, false, true)' generated/publish.gt
./go4t eval 'canPublish(true, true, true)' generated/publish.gt
```

The calls print `true` and `false`. Open `generated/publish.gt` to inspect
the decision and its proofs. Remove `publishWhenReady` from the **input**
and rerun `synth`: `UNDERSPECIFIED` identifies `canPublish(true, false, true)`.
Both answers are still legal. The compiler asks you to settle the policy
instead of guessing.

Finite synthesis accepts Booleans, enums without payloads and flat records of those
types. You still decide which facts matter and whether the laws express
your intent. [Try a conflict and call the result from Go](docs/law-first.md).

## What if the rules are complete but wrong?

A service might keep waiting even when it should publish. In the
[access policy](cmd/go4t/testdata/access/policy.gt), `rules` defines the
answer. This separate requirement checks it **after** synthesis:

```text
invariant canPublish(o Seen)
  requires !o.revoked && !o.fault && !o.replaced
  requires o.ready
{ decide(o) == Publish }
```

Change the `publish` row to return `Wait`. Every input still has exactly
one answer, but `canPublish` now gives a counterexample. No new file is written.

[Try the one-line change](docs/law-first.md#check-a-requirement-without-defining-the-answer)
and see how `--plan auto` finds a shared test while checking all 128 inputs.
You can also [check whether an action is permitted and compare several calls](docs/cli.md#plan-a-decision-and-check-independent-requirements)
without writing a proof script.

## Replace a Go decision without changing its types

A retired branch should reopen on a **new** revision. What if the laws say
to reopen it on the same revision too? The compiler can prove that policy
and still produce the wrong replacement for your application.

`go4t synth --against` compares the generated function with the original
on the inputs you specify. It keeps private Go types, adds no go4t runtime
dependency and leaves your source untouched. [Try the one-line mistake](docs/law-first.md#catch-a-wrong-law)
or [see the v0.18.0 release notes](https://github.com/reoring/go4t/releases/tag/v0.18.0).

[Verification contracts](docs/cli.md#verification-contracts) check what the
Go inputs preserve, report external assumptions separately, and let you
replay a model failure against a Go test fixture.

## Discover a law from transitions

The [request counter](examples/discovery/requests.gt) defines `initial` and
`step`, but no law. Ask what stays constant and check the generated proof:

```sh
out=$(mktemp -d)
go4t discover examples/discovery/requests.gt --family conservation --emit-proof "$out/proof"
go4t check "$out/proof"
```

The result is `issued == pending + completed + cancelled` in wrapping Int
arithmetic. [Compare a later revision](docs/cli.md#discover-laws-of-a-transition-system)
against that equation without asking the finder to guess it again.

## Prove a safety property across transitions

Can a queued write become visible after its receiver closes? In the
[delivery model](cmd/go4t/testdata/induction/delivery.gt), `go4t prove`
finds the supporting fact: any pending write at a closed receiver has
already been invalidated. Check the generated laws independently:

```sh
out=$(mktemp -d)
go4t prove cmd/go4t/testdata/induction/delivery.gt --strengthen auto --emit-proof "$out/proof"
go4t check "$out/proof"
```

[Try the broken fence](docs/cli.md#prove-inductive-safety) to see the difference
between a failed induction step and a failure reachable from the initial state.

What if a second receiver can interfere? [Compose guarantees](docs/cli.md#compose-guarantees-on-one-model)
for three receivers. go4t looks for helpers within each field group but checks
all twelve events, including the other receivers' writes.

```sh
go4t prove cmd/go4t/testdata/composition/delivery.gt --composition Delivery --strengthen auto
```

## Prove safety without enumerating generation numbers

In the [reservation model](cmd/go4t/testdata/symbolic/reservation/model.gt),
delivery advances the generation without comparing the reserved number.
Why is that safe? `go4t prove --engine cegar` finds that a pending,
unrevoked request reserves `current + 1`. It turns this condition into
ordinary laws over the original model.

```sh
model=cmd/go4t/testdata/symbolic/reservation/model.gt
out=$(mktemp -d)
go4t prove "$model" --engine cegar --emit-proof "$out/proof"
go4t check "$out/proof"
go4t prove "$model" --engine cegar --check "$out/proof"
```

The last command also checks that the proof addresses the selected model
and property. Neither recheck needs Z3 or a new search.
[Supported models, limits and counterexamples](docs/cli.md#find-a-safety-proof-without-enumerating-detail-states).

## Prove safety for any finite number of workers

Can two workers hold the same lock? With [one rule for every worker](cmd/go4t/testdata/populations/writers.gt),
go4t can prove exclusion without choosing a population size. Check the generated
laws, including induction over the worker list and the history of actions:

```sh
out=$(mktemp -d)
go4t prove cmd/go4t/testdata/populations/writers.gt --population Writers --strengthen auto --emit-proof "$out/proof"
go4t check "$out/proof"
```

`--population` assumes a fixed membership with identical rules, not identical
local states. [Compare fixed-size searches with and without symmetry](docs/cli.md#verify-a-population-of-identical-workers).
Closing a finite search does not prove the result for other sizes.

## Was approval granted before publication?

In [this intentionally broken model](examples/guided/publication/model.gt),
`Live` always counts as approved, even after a direct jump from `Waiting`.
The first command shows why the state check passes. The second exits 1
with the unapproved `Publish` and the missing distinction.

```sh
model=examples/guided/publication
go4t explore "$model" --reach Publication --analyze-vacuity --sensitivity
go4t explore "$model" --history PriorApproval
```

[Check histories](docs/cli.md#check-history) ·
[Collect and replay multiple failures](docs/cli.md#collect-counterexamples)

## Did the test ever publish?

“Every publication is approved” also holds if nothing is ever published.
[Check that publication happens](docs/cli.md#check-activation), then run
and replay a single race on the same model:

```sh
model=examples/adequacy/publication
out=$(mktemp -d)
go4t explore "$model" --reach Publication
go4t simulate "$model" --scenario Race --seed 42 --emit-evidence "$out/run"
go4t simulate "$model" --replay "$out/run"
```

The graph and the recording answer different questions. The first checks
every reachable state; the recording tests one order of explicit actions.
[Generate inputs and reduce a failing property](docs/cli.md#generate-and-replay-inputs).

## Did a retry charge twice?

The [recorded calls](examples/counterexamples/reservation/double-charge.json)
include a lost reply. Even allowing that call to take effect, no legal order
can explain the balance of 80. This command deliberately exits 1:

```sh
dir=examples/counterexamples/reservation
go4t linearize "$dir" --history "$dir/double-charge.json" --shrink prefix
```

[Check a recorded history, shrink a failing trace, or see which mutations your requirements miss](docs/cli.md#check-recorded-calls).

## Will cleanup ever finish?

A controller can keep a resource safe but lose its cleanup plan on every
restart. Ask go4t for a repeatable failure and the scheduling assumptions
that would rule it out:

```sh
model=controller/finalizer/model
go4t explore "$model" --progress Cleanup --suggest-fairness
go4t explore "$model" --progress Cleanup --fairness declared
```

The first command deliberately exits 1 with `COUNTEREXAMPLE`. Suggestions
do not change the verdict. The second returns `EXHAUSTIVE` under the
declared assumptions, not a guarantee about a real provider.
[Replay the loop and check external evidence](docs/cli.md#check-eventual-completion).

## Which states can cleanup tell apart?

The Finalizer has 748 reachable states. Only 32 are distinguishable under
the `Cleanup` progress contract. Build a smaller model, check its certificate
against the original, then use it to check progress:

```sh
out=$(mktemp -d)
go4t abstract controller/finalizer/model --preserve-progress Cleanup --emit-model "$out/review"
go4t abstract controller/finalizer/model --preserve-progress Cleanup --check "$out/review"
go4t explore controller/finalizer/model --progress Cleanup --using-abstraction "$out/review" --fairness declared
```

The [checked quotient](docs/cli.md#build-a-checked-quotient) preserves the
selected behavior, not every observation. Construction still enumerates
the original model. An exact abstraction is not a safety verdict.

## Does the Go implementation follow the model?

Generate a transition cover for the Finalizer, including operations that
leave the state unchanged:

```sh
out=$(mktemp -d)
go4t explore controller/finalizer/model --conformance Cleanup \
  --coverage transitions --emit-traces "$out/review"
```

`EXHAUSTIVE` covers the model's 11,220 transitions. It does not mean the
controller was executed. [Compare the suite with a Go test adapter](docs/cli.md#compare-model-traces-with-go)
to check observations, effects and call budgets. Even a complete match is
`TESTED` on the paths you ran.

## Four laws, one Kubernetes reconciler

[WebApplication](controller/example/policies/web/policy.gt) binds an existing Go
API to four choices: pause, wait for a Database, wait for a Secret, or maintain
the application. go4t derives that decision and checks it together with a
reusable controller policy. The generated reconciler uses a Go library to
watch dependencies, manage a ConfigMap, Deployment and Service, and report
`Ready`. The application supplies the types, manager and permissions.

We tested the exported planner on **172,800 input combinations**. In Kind,
a config change rolled a new Pod without changing the Service IP.
[Reproduce the checks and see what the proofs don't cover](docs/law-first.md#four-laws-in-a-controller).

## Check one Go function

Already have an implementation? [This Go function](examples/direct-go/policy/decision.go)
makes the same decision. The `//go4t:verify` comment tells go4t which function to read.

```go
//go4t:verify
func canPublish(ready, revoked, confirmed bool) bool {
	if revoked || !ready {
		return false
	}
	return confirmed
}
```

A Go test could check that `canPublish(true, true, true)` returns `false`.
The rule we care about is broader: **once permission is revoked, nothing
should be published, regardless of readiness or confirmation.**

go4t calls a rule like this a **law**. Here it is in a [separate file,
`check.gt`](examples/direct-go/check.gt):

```text
law revokedNeverPublishes(ready Bool, confirmed Bool) {
  canPublish(ready, true, confirmed) == false
} proof {
  auto
}
```

The second argument is always `true`: permission has been revoked. We left
`ready` and `confirmed` open, so the answer must be `false` for all four
combinations. `auto` asks go4t to find a proof.

### Try it

With Go 1.22 or later, run these commands from the root of this repository.
Both files are already there.

```sh
go build -o ./go4t ./cmd/go4t
./go4t check examples/direct-go/...
```

```text
EXTRACTED examples/direct-go/policy:canPublish (not a proof)
```

**This is the expected output.** `EXTRACTED` means go4t could read the Go
function. The annotation alone proves nothing, hence `not a proof`. In this
example `check` also verifies the two laws in `check.gt`. Both pass, so the
command exits with status 0.

Why two laws? A function that *always* returns
`false` would pass the first law. The second says exactly when to publish:
the release must be ready, permission must not be revoked, and someone must
have confirmed it. When all three conditions hold, publication must be allowed.

**Try breaking it.** In `decision.go`, change `if revoked || !ready` to
`if !ready` and rerun `check`. This time the check fails and prints a
**counterexample** for the first law:

```text
counterexample: ready = true, confirmed = true
```

Remember that the law fixed `revoked` at `true`. So this is the very call we
started with: `canPublish(true, true, true)` now returns `true`. Undo the edit
when you're done.

See [Laws: scope and limits](docs/laws.md) for more examples and
[what the checker trusts](docs/laws-trust.md) for the assumptions behind a proof.

## Use go4t in your own Go project

```sh
go install github.com/reoring/go4t/cmd/go4t@v0.18.0
```

Put the install directory on `PATH`. In your Go module, start with
`go4t analyze ./...` to see which functions go4t can read. This step doesn't
prove anything yet.

| What do you want to know? | Command | What you need |
| --- | --- | --- |
| Does my policy meet a separate requirement? | `go4t synth policy.gt --plan auto -o generated.gt` | [Defining rules and an independent invariant](docs/cli.md#plan-a-decision-and-check-independent-requirements) on a flat Boolean record. |
| Did a refactor change the return value? | `go4t verify --base HEAD` | Changes between HEAD and your working tree. No annotations. |
| Does a function follow a rule? | `go4t check ./...` | `//go4t:verify` on the Go function and a law in a separate file. |
| Can a fact go stale while I wait for an API call? | `go4t freshness policy.gt --go . --func Reconcile` | A file describing what each call can change. |
| Which sequence of retries or restarts can cause a failure? | `go4t explore ./...` | [An initial state, event transitions and a safety condition](examples/verified-lifecycle/lifecycle.gt). |

`verify` asks **whether the answer changed**. If both versions have the same
bug and return the same answer, the comparison won't catch it. To check
**whether the answer is right**, use `check` with a law. Neither tells you
whether the release was actually published.

Use `verify` only on trusted code: it can run Go package initializers.
See [comparing commits, choosing input ranges and using Z3](docs/cli.md#keep-production-code-in-go).

## What if the decision was right but the clock reading is old?

A gate may open a connection only before a deadline. The [original Go code](examples/freshness/before/gate.go)
reads the clock, then checks for a wake request. Here's how it can go wrong:

1. The clock reads 1 nanosecond before the deadline. It's safe to open.
2. The lookup returns exactly at the deadline. No wake request is pending.
3. The gate calls `Open` based on the earlier reading. It's too late.

The [fix](examples/freshness/after/gate.go) reads the clock **after** the
lookup. With the same timing, the gate now calls `Drain` instead of `Open`.
Compare both versions from the repository root using the binary you built earlier:

```sh
./go4t freshness examples/freshness/deadline.gt \
  --go examples/freshness/after --func Reconcile \
  --against examples/freshness/before
```

| Result | Meaning |
| --- | --- |
| `before.verdict: COUNTEREXAMPLE` | The original can break the rule if the lookup crosses the deadline. |
| `verdict: EXHAUSTIVE` | Every path through the revised function respects the rule under the stated assumptions. |

go4t reads the call order from Go. You supply the [assumptions](examples/freshness/deadline.gt):
time can advance during the lookup, but the deadline is fixed. The check ends
when the call starts. A [separate model](examples/verified-time/time.gt) shows
how a request sent on time can still arrive late.

## Write the same publishing rule in go4t

It's hard to read `canPublish(true, true, true)` without looking up the
argument order. Let's give permission two named states, `Granted` and `Revoked`.
Save this as `publish.gt`:

```go4t
package main

type Permission = Granted | Revoked

func canPublish(ready Bool, permission Permission, confirmed Bool) Bool {
  match permission {
    Granted => ready && confirmed
    Revoked => false
  }
}

law revokedNeverPublishes(ready Bool, confirmed Bool) {
  canPublish(ready, Revoked, confirmed) == false
}

func main() IO[Unit] {
  println(debug(canPublish(true, Revoked, true)))
}
```

```sh
go4t check publish.gt
go4t run publish.gt
```

`check` proves the law. `run` prints the answer for one input: `false`.

- Add `Suspended` to `Permission` and `check` tells you which case the `match` is missing.
- `canPublish` can only use the values it's given. Printing the answer is the job of `main`, which returns `IO[Unit]`.
- Proved laws add no runtime code. You can [call a single generated function from Go](examples/go-decision-template).

## When is a test enough?

With three booleans, it's easy to test all eight combinations in Go. Now
consider a Kubernetes controller that must skip any Pod owned by a DaemonSet.
The DaemonSet could be **anywhere** in the list of owners. [This example](examples/node-drain-typed/decide.gt)
proves that the function finds it regardless of the length or order of the list.

A proof covers only what the law says. If you add a `requires` clause, it
covers only inputs that meet that condition. Keep integration tests for whether
the API returns the right owners and which Pods the controller actually evicts.

When reading results from `verify`, `freshness` or `explore`, look at the scope.
`PROVED` means a proof succeeded. `EXHAUSTIVE` means the check covered the
specified inputs, analyzed paths or reachable model states. Unsupported
operations, search limits and inconclusive results don't count as successes.

## Examples

- **Automatic planning.** An eleven-flag connection policy that previously needed a manual split now checks as one decision. The generated Go matched the previous model on 1,024 inputs. [Why the planner kept it flat](docs/adr/0043-observation-planning.md#measured-consequences).
- **Generated replacements.** Three decisions in a preview environment controller matched the original Go on 27,677 inputs and passed 27 existing tests. None of the 16 measured paths allocated on the heap. [Measurements and limits](docs/adr/0041-native-go-synthesis.md#measured-consequences).
- **Existing Go functions.** Of ten functions selected from a Kubernetes platform, go4t extracted nine automatically. The original and generated Go agreed on 13,390 inputs. Two functions needed extra comparison code. The tenth called an unsupported external method.
- **Kubernetes.** One [controller keeps its client in Go](examples/approval-controller). Another [runs entirely in go4t](examples/node-drain-typed) and completed all 839 drain and recovery cycles in a three-hour test.
- **Runtime cost.** In [our benchmarks](bench/PERF.md), updating a persistent `Map` in a loop took 19–24 times as long as the equivalent Go code. That figure doesn't apply to reads.

The [evaluation](docs/evaluation.md) includes a comparison with randomized Go tests using `rapid` and notes from the ports.

## Documentation

| Document | What you'll find |
| --- | --- |
| [From laws to Go](docs/law-first.md) | Review an AI-written policy, synthesize a function and test a generated reconciler. |
| [CLI reference](docs/cli.md) | Commands, exit codes and [observation freshness](docs/cli.md#observation-freshness). |
| [Tutorial for Go developers](docs/tutorial.md) | Types, I/O and laws explained through Go examples. |
| [First synthesis walkthrough (Japanese)](docs/synthesis-tutorial.ja.md) | Derive a Go function and try a generated operator without a cluster. |
| [Laws](docs/laws.md) | What you can prove and how to write proofs. |
| [Go interop](docs/go-interop.md) | Generate Go with `--emit-go` or call Go packages with `go:` imports. |
| [Runnable examples](examples/README.md) | Commands for each example. |
| [Language specification](SPEC.md) and [standard library](docs/stdlib.md) | Syntax, types and available functions. |
| [Editor setup](editors/README.md) and [agent skill](skills/go4t-dev/SKILL.md) | VS Code, LSP and coding agent instructions. |
| [Architecture decisions](docs/adr/README.md) and [design history](docs/history/DESIGN.md) | Why the language works the way it does. |

**Version:** These examples target [v0.18.0](https://github.com/reoring/go4t/tree/v0.18.0).
Pin the compiler and examples to the same version. Syntax and Go interop can change before 1.0.
See [known limitations](SPEC.md#9-known-limitations).

## License

[Apache License 2.0](LICENSE)

The illustration adapts Renée French’s [Go Gopher](https://go.dev/blog/gopher)
([CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)).
