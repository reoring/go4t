# go4t — Go for types

[日本語](README.ja.md)

<p align="center">
  <img src="docs/gopher-proof.svg" width="520" alt="The Go Gopher finishing a proof on a blackboard: if A implies B and B implies C, then A implies C.">
</p>

go4t checks whether a **Go function follows a rule for every input**. You can
keep the function in Go without adding a runtime dependency, or write it in
the go4t language and compile it to Go.

Suppose a release is ready and someone has confirmed it. Then, just before
publication, someone revokes permission. Will your code still publish it?

## Check one Go function

[This Go function](examples/direct-go/policy/decision.go) returns `true` if the
release can go ahead. The `//go4t:verify` comment tells go4t which function to read.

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
go install github.com/reoring/go4t/cmd/go4t@latest
```

Put the install directory on `PATH`. In your Go module, start with
`go4t analyze ./...` to see which functions go4t can read. This step doesn't
prove anything yet.

| What do you want to know? | Command | What you need |
| --- | --- | --- |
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

If you only have laws, [synthesize a finite decision](docs/cli.md#synthesize-a-decision)
with `go4t synth`. It reports an input if two answers are still possible.
For Kubernetes, [generate a reconciler](docs/cli.md#generate-a-controller) from
two intent laws and a binding to your Go API.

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

- **Existing Go functions.** Of ten functions selected from AppThrust, go4t extracted nine automatically. The original and generated Go agreed on 13,390 inputs. Two functions needed extra comparison code. The tenth called an unsupported external method.
- **Kubernetes.** One [controller keeps its client in Go](examples/approval-controller). Another [runs entirely in go4t](examples/node-drain-typed) and completed all 839 drain and recovery cycles in a three-hour test.
- **Runtime cost.** In [our benchmarks](bench/PERF.md), updating a persistent `Map` in a loop took 19–24 times as long as the equivalent Go code. That figure doesn't apply to reads.

The [evaluation](docs/evaluation.md) includes a comparison with randomized Go tests using `rapid` and notes from the ports.

## Documentation

| Document | What you'll find |
| --- | --- |
| [CLI reference](docs/cli.md) | Commands, exit codes and [observation freshness](docs/cli.md#observation-freshness). |
| [Tutorial for Go developers](docs/tutorial.md) | Types, I/O and laws explained through Go examples. |
| [Laws](docs/laws.md) | What you can prove and how to write proofs. |
| [Go interop](docs/go-interop.md) | Generate Go with `--emit-go` or call Go packages with `go:` imports. |
| [Runnable examples](examples/README.md) | Commands for each example. |
| [Language specification](SPEC.md) and [standard library](docs/stdlib.md) | Syntax, types and available functions. |
| [Editor setup](editors/README.md) and [agent skill](skills/go4t-dev/SKILL.md) | VS Code, LSP and coding agent instructions. |
| [Architecture decisions](docs/adr/README.md) and [design history](docs/history/DESIGN.md) | Why the language works the way it does. |

**Version:** go4t is pre-1.0. Syntax and Go interop can change. Replace
`@latest` with `@v0.2.0` to pin [release v0.2.0](https://github.com/reoring/go4t/releases/tag/v0.2.0).
See [known limitations](SPEC.md#9-known-limitations).

## License

[Apache License 2.0](LICENSE)

The illustration adapts Renée French’s [Go Gopher](https://go.dev/blog/gopher)
([CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)).
