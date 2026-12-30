# From laws to Go

[日本語](law-first.ja.md)

**Ask a coding agent for the rules before asking for code.** For example:

> Write laws for a release decision. A release must be ready, permission
> must not have been revoked, and someone must have confirmed it. State when
> publication must succeed too. Leave the function body to `go4t synth`.

You review what the inputs mean and which outcomes are acceptable. The
compiler needs no model, prompt or network service to derive the decision.
It requires a single answer for each input, not a single possible spelling
of the code. Its ordinary proof checker then checks the emitted program
against the original statements. A completely specified but wrong requirement
can still pass. For example, omitting revocation **from the inputs** prevents
the compiler from asking about it.

## Find a gap, then a contradiction

Use the [README's `rules.gt`](../README.md#start-with-the-laws) with all four
laws intact. Run from the root of a `v0.13.1` checkout. The first
part needs Go 1.22 or later. Keep deliberately broken inputs in a scratch
directory so you can compare diagnostics without changing the original.

```sh
work=$(mktemp -d)
go build -o "$work/go4t" ./cmd/go4t
sed '/^law publishWhenReady/d' rules.gt > "$work/incomplete.gt"
"$work/go4t" synth "$work/incomplete.gt"
```

Expect a nonzero exit and `UNDERSPECIFIED`. The three negative laws each
constrain four inputs, but they overlap. Together they constrain seven of
the eight. For `canPublish(true, false, true)`, both `false` and `true` fit.

Now make the opposite mistake. Require publication even after revocation:

```sh
cp rules.gt "$work/conflict.gt"
printf '\nlaw forcePublish() { canPublish(true, true, true) == true }\n' >> "$work/conflict.gt"
"$work/go4t" synth "$work/conflict.gt"
```

Expect `CONFLICT`, also nonzero. The same input must return `false` under
`revoked` and `true` under `forcePublish`. Reordering the laws cannot fix it.
`UNKNOWN` and `UNSUPPORTED` are different: neither establishes a contradiction.
Stop after a failed generation; an older output file can still be present.

## Call the decision from Go

Return to the original input. Use a fresh directory **inside** the repository
so the generated package can import the runtime from the root Go module.

```sh
out=$(mktemp -d ./publish-demo-XXXXXX)
"$work/go4t" synth rules.gt -o "$out/publish.gt"
"$work/go4t" check "$out/publish.gt"
"$work/go4t" build --emit-go "$out" --package publish "$out/publish.gt"
cat > "$out/publish_test.go" <<'GO'
package publish

import "testing"

func TestPublication(t *testing.T) {
    for bits := 0; bits < 8; bits++ {
        got := CanPublish(bits&4 != 0, bits&2 != 0, bits&1 != 0)
        if got != (bits == 0b101) {
            t.Errorf("%03b: got %v", bits, got)
        }
    }
}
GO
go test "$out"
```

Inspect `publish.gt` for the generated decision and proof scripts, and
`go4t_export.go` for the public Go API. The test uses an independent oracle:
only `101` may publish. `build` alone does not check laws. The proof covers
the pure answer, not whether another process publishes the release later.
See [the finite fragment and limits](cli.md#synthesize-a-decision).

## Check a requirement without defining the answer

The last example used a Go test as a second opinion. You can also state an
independent requirement **before you have any Go code**. Take the
[access policy](../cmd/go4t/testdata/access/policy.gt): a ready service must
publish unless access was revoked, a fault occurred, or the resource was
replaced. `canPublish` checks that requirement, even if the rules say otherwise.

Run this section on its own from the repository root:

```sh
work=$(mktemp -d)
go build -o "$work/go4t" ./cmd/go4t
policy=cmd/go4t/testdata/access/policy.gt
"$work/go4t" synth "$policy" --plan auto -o "$work/access.gt" &&
"$work/go4t" check "$work/access.gt"
```

Read the JSON on stderr. `plan.cut` groups `revoked`, `fault` and `replaced`.
The second decision uses that one result, `ready` and `connected`. `logged`
is never read. `retry` changes which rule applies but not the answer. Both
fields stay in the input type. The two eight-entry tables still have to agree
with the original decision on all 128 inputs (`plan.validated`).

Why does `canPublish` have **eight** satisfying inputs? Its four conditions
leave `connected`, `retry` and `logged` free. Publishing must work for all
eight combinations. Now make a consistent mistake in a scratch copy:

```sh
sed '/publish: o.ready/s/=> Publish/=> Wait/' "$policy" > "$work/wrong.gt"
"$work/go4t" synth "$work/wrong.gt" --plan auto -o "$work/rejected.gt"
```

The command exits nonzero. In `obligations`, find `canPublish` with
`status: COUNTEREXAMPLE`, `expected: Publish` and `actual: Wait`. The input
with only `ready` set is enough to reject the policy. There is no
`rejected.gt`; the earlier `access.gt` still describes the good policy.

If you **delete** the `publish` row instead, you get `UNDERSPECIFIED`.
An invariant cannot supply an answer. Review it against the original
requirement, not just the rules: if both encode the same mistake, both
may pass. [CLI options and limits](cli.md#plan-a-decision-and-check-independent-requirements).

## Catch a wrong law

Suppose a retired branch should reopen only on a new revision. The
[original Go function](../cmd/go4t/testdata/retirement/decision.go) has a
private signature, `func decide(s snapshot) plan`. No adapter is needed.
Run this example from the repository root on **trusted code only**: comparison
executes Go package initialization as well as the decision.

```sh
work=$(mktemp -d)
go build -o "$work/go4t" ./cmd/go4t
fixture=cmd/go4t/testdata/retirement
"$work/go4t" synth "$fixture/retirement.gt" --against "$fixture" \
  --func decide --domain "$fixture/domain.json" --emit-go "$work/review"
```

The [first stage](../cmd/go4t/testdata/retirement/eligibility.gt) decides
whether to keep the branch. The [second](../cmd/go4t/testdata/retirement/retirement.gt)
uses that answer and the current state to pick an action. Inside `rules`,
each `when` adds a condition to every enclosed law. For an eligible, absent
branch with a recorded retirement, these two rows distinguish revisions:

```text
identicalHead: o.hasHead && o.sameHead => Retired
newActivity: o.hasHead && !o.sameHead => Rearm
```

Inspect `review/candidate.go` and `review/evidence.json` under `$work`.
The two stages cover 4 and 512 Boolean input combinations independently.
The Go comparison checks 1,152 snapshots: seven flags and three choices
each for the previous and current revisions. `EXHAUSTIVE` covers those
snapshots, not all strings.

Now change only `identicalHead` in a scratch copy. Leave the original Go alone.

```sh
cp "$fixture/eligibility.gt" "$work/"
sed '/identicalHead:/s/=> Retired/=> Rearm/' "$fixture/retirement.gt" > "$work/wrong.gt"
"$work/go4t" synth "$work/wrong.gt" --against "$fixture" \
  --func decide --domain "$fixture/domain.json" --emit-go "$work/rejected"
```

Expect a nonzero exit and `COUNTEREXAMPLE`. The new rules still specify one
answer for every input. But for the same nonempty revision the candidate
reopens the branch and the original leaves it retired. No `rejected`
directory is created. The earlier `review` still holds the successful
candidate. [Read the binding and comparison rules](cli.md#keep-the-original-go-signature)
before using this on your own package.

## Four laws in a controller

**When both dependencies are unavailable, which one should the operator
report first?** In [the WebApplication example](../controller/example/policies/web/policy.gt),
`needDatabase` applies even if the Secret is missing. `needSecret` requires a
ready Database. This makes the precedence explicit and reviewable. Dropping
that precondition creates a conflict. Returning `Pause` even when both are
ready is consistent but fails the recipe's separate `webCanProgress` law.

| Who supplies it | What it does |
| --- | --- |
| Application | Binds [Go types](../controller/example/api/web.go) and fields, supplies four intent laws, registers the manager and grants permissions. |
| `go4t controller` | Synthesizes `intent`, checks it with the [shared planner](../internal/recipe/web_plan.gtinc), emits `policy.gt`, Go exports and a typed reconciler. |
| [Go library](../controller/webapp) | Watches dependencies, reads object identities and versions, and applies at most one conditional write per pass. |

The example requires the [controller module's Go toolchain](../controller/go.mod)
(Go 1.26.9 or later) and Kubernetes dependencies. The following needs no
cluster. Run this block from the repository root; the subshell keeps your
working directory unchanged.

```sh
(
  set -e
  cd controller
  go generate ./example ./finalizer
  go run github.com/reoring/go4t/cmd/go4t check example/web/policy.gt
  go test ./example -run '^TestWeb(Intent|Decide|DecisionProduct)$'
  go run github.com/reoring/go4t/cmd/go4t test example/model
  for model in example/model finalizer/model workflow/workflow.gt; do
    go run github.com/reoring/go4t/cmd/go4t check "$model"
    go run github.com/reoring/go4t/cmd/go4t explore "$model" --invariant safe
  done
)
```

The example needs no hand-written `Reconcile` or application proof script.
The generator does not infer a CRD, invent a cleanup protocol or grant RBAC.
[Controller bindings and permissions](cli.md#generate-a-controller) describe
what a consuming application must provide.

## What we checked

These results were obtained on [the implementation revision](https://github.com/reoring/go4t/commit/96b67d62e2).
The rows measure different things: an input tuple is not an execution trace.

| Check | Result | Scope |
| --- | ---: | --- |
| [WebApplication intent](../controller/example/web_policy_test.go) | 8 inputs | All assignments to three Boolean fields. |
| [Generated Go planner](../controller/example/web_contract_test.go) | 172,800 inputs | Five flags, two five-way dependencies, three six-way child observations. Includes inconsistent snapshots. |
| [WebApplication model](../controller/example/model) | 33,022 states | Stale observations, restart, lost reply, replacement and delayed delivery. |
| [Finalizer model](../controller/finalizer/model) | 748 states | Cleanup when a live prerequisite disappears. |
| [Receiver model](../controller/workflow/workflow.gt) | 3,320 states | Epoch replacement, withdrawal, expiry and terminal closure. |

All three `safe` searches returned `EXHAUSTIVE` within their finite models.
Six intentionally stronger or unsafe alternatives produced counterexamples.
Replaying each trace against `safe` returned `TESTED`, not a new proof. One
example is a child write sent before Database withdrawal and accepted after it.
An object version check on the child cannot freeze another resource. The
[external operation example](cli.md#external-cleanup-and-replay) instead puts
the epoch and deadline checks at the receiver that accepts the write.

**Kubernetes checks were separate.** [envtest 1.37](../controller/example/web_envtest_test.go)
exercised status conflicts, preservation of unrelated fields, metadata-only
Secret requests and watch recovery. A stable eligible pass made six client
reads and no writes. [Kind 1.36.1](../controller/example/web_kind_test.go)
rolled a new Pod after a config change, preserved the Service IP, and garbage
collected the children after the Database was removed and the parent deleted.
These tests do not establish universal progress or instantaneous revocation.

For the API-server tests, set `KUBEBUILDER_ASSETS` to a matching envtest binary
directory, then run `(cd controller && go test ./example ./finalizer -run Envtest)`.
The Kind tests install CRDs and create and delete resources. Use only a fresh,
disposable Kind cluster with its own kubeconfig. Preload the image tagged
`localhost:5099/library/memcached:1.6.38-alpine` into the node, set
`GO4T_KIND_KUBECONFIG` to that file and run `(cd controller && go test ./example -run Kind)`.
Delete the test cluster afterwards. Without those variables the corresponding
tests skip. See [ADR 0039](adr/0039-controller-composition.md) for assumptions.
