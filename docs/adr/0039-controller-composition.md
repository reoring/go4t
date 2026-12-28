# ADR 0039: Compose checked controller libraries around one reconciler

Status: Accepted (design).

## Context and goal

[OwnedConfigMap](0038-controller-recipes.md) already generates a controller
from a typed binding and two laws. Its [policy](../../internal/recipe/policy.go)
combines `intent` with `_step`, while the [Go library](../../controller/ownedconfigmap/binding.go)
observes one child and applies one effect. Running three such reconcilers
independently would give three answers to “what happens next?”, no single
owner of `Ready`, and no ordering between creation and cleanup.

Generate **one** `WebApplication` reconciler that waits for a Database and a
Secret, maintains a ConfigMap, Deployment and Service, and reports `Ready`.
The author supplies typed bindings and domain laws, not a reconcile loop or
proof scripts. Retain `go4t controller FILE.gt -o DIR`, ordinary checked
`policy.gt`, Go exports, and `Reconciler{Client: c}.SetupWithManager(mgr)`.
Do not change the effects, RBAC or generated API of `OwnedConfigMap`.

## Author boundary

One versioned recipe binds a fixed resource graph. Its directives describe
typed bindings, not a general-purpose language for executing Kubernetes operations.
Paths following a type are exported Go selectors relative to that type.

```text
package webapp
//go4t:web-application-v1 example.org/api/v1.WebApplication example.org/api/v1.Database
//go4t:inputs Spec.Suspended Spec.DatabaseRef Spec.SecretRef
//go4t:workload Spec.Image Spec.Config Spec.Replicas Spec.Port
//go4t:ready Status.Conditions

law suspended(o Observation) requires o.suspended {
  intent(o) == Pause
}
law needDatabase(o Observation) requires !o.suspended requires !o.databaseReady {
  intent(o) == WaitDatabase
}
law needSecret(o Observation) requires !o.suspended requires o.databaseReady requires !o.secretReady {
  intent(o) == WaitSecret
}
law maintain(o Observation) requires !o.suspended requires o.databaseReady requires o.secretReady {
  intent(o) == Maintain
}
```

The recipe supplies `Observation` and `intent` as specified in
[0040](0040-finite-record-synthesis.md). All eight observations are valid.
The laws, not their order, make suspension win over both waits and the database
wait win over the secret wait. Local policy controls **live maintenance only**.
The library checks separately that `Maintain` implies both gates and no pause,
that an eligible input can progress, and that each wait names an unmet gate.
A total policy that always pauses must fail this recipe even though it can
satisfy weaker local laws. Never silently add a guard to fix the user's policy.

The sample assumes namespaced APIs, a status subresource and standard
`[]metav1.Condition`. References contain same-namespace `Name` and `UID`
strings, both required. An explicitly rebound UID is a new intent. The
workload uses nonempty image, string config, positive `int32` replicas and a
valid `int32` TCP port. Reject incompatible types at generation; validate
values before writes. An invalid value produces a typed blocker, not a panic
or a guessed default. The application owns schemas, scheme registration,
manager scope, deployment and grants. The generator does not install them.

## Model, ownership and composition

The aggregate is one primary UID and its declared projections. A request key
is a lookup hint, not the identity of the aggregate. Each pass reconstructs
observations; no hidden in-memory phase survives restart. Keep UIDs, versions,
object bytes and typed patch payloads in Go. Only classified facts enter the
finite policy. Never narrow a UID or resource version to a small integer.

| Library | Input and result | Invariant or execution obligation |
| --- | --- | --- |
| `Identity` | Expected binding and observed metadata → absent, matching, replaced or deleting | Bind kind, namespace, name, UID and controller owner as applicable. A matching name alone grants nothing. |
| `Dependency` + `Watch` | Reference and observation → ready, pending, missing or invalid binding; wake keys | No read failure becomes absence. Index references by namespace/name, including missing targets. |
| `Projection` | Primary and declared inputs → desired owned fields and equality | Use the same field set to compare and write. Preserve defaults and other writers' fields. |
| `OwnedResource` | Child identity, deletion and drift → create, repair, wait, block or current | No adoption, force takeover or implicit replacement. A concrete adapter must implement each effect. |
| `Condition` | Classified outcome and observed primary generation → owned condition delta or no change | A single writer for each condition type. No generation promotion or timestamp-only writes. |
| `Finalizer` | Deletion, durable cleanup identity and authoritative completion evidence → protect, clean, wait or release | Opt in only for work garbage collection cannot do. Never wait on creation prerequisites to start cleanup. |

Compose small, ordinary go4t functions rather than synthesizing the cross
product of the entire cluster. Each library contributes typed inputs, a pure
function, non-optional laws, read/write requirements, and the event that can
invalidate its result. The compiler specializes those functions once. Only
`intent` is a synthesis target. One pure planner chooses an action; Go must
not repeat priority decisions. An action identifies one registered projection
and operation, not an arbitrary callback or a list of writes.

The plan has three distinct outputs: the selected domain reason, **at most one**
mutation (`None`, child create/repair, status patch, or explicitly registered
cleanup work), and a wake source. Transport errors remain errors. The executor
binds an action to the exact snapshot that produced it, checks its preconditions,
performs it once and returns. A later pass observes the result. A conflict or
unknown write outcome restarts from observation through the queue, never a
blind retry of an old patch. Normal waits are not errors.

## WebApplication plan

1. Read the primary. Missing ends the pass. A read error returns without a
   write. **Deletion selects cleanup before any dependency lookup**, including
   when suspended, invalid or missing credentials. The example uses ordinary
   owner-reference garbage collection; it has no finalizer and issues no
   deletes. An opt-in cleanup recipe is described below.
2. For a live primary, validate bindings and observe the inputs needed by
   `intent`. Never invent `false` for an unread input. A short-circuit may
   skip a read only if every completion gives the same action **and reason**.
   A failed required read returns an error, not permission to remove a child.
   Pause and waits preserve all children. Pause is not scale-to-zero or denial
   of already running traffic.
3. Under `Maintain`, classify children. A foreign child, immutable mismatch
   or terminating child prevents new maintenance; select the first blocker
   in the declared order below. Otherwise choose the first missing or drifted
   child in that order. Do not wait for Deployment availability before creating
   its Service. Observe rollout only after all declared fields are current.
4. Compute the one desired `Ready` condition. Publish a changed non-ready
   condition before a pending child write. Once that condition matches, take
   the child action; status must not starve it. Publish success only from a
   subsequent complete observation. A status-only write must cause another
   pass when work remains (watch the primary status or explicitly requeue).
   Do not use a generation-only predicate that loses that wake-up.
5. With no work, return without writes, repeated Events or polling. Waits
   without a watch require a declared bounded wake. An invalid binding waits
   for a primary change. Conflicts and read failures use queue error handling.

All children share the primary namespace and name, distinguished by kind,
and have a controller reference to its exact UID. Child watches include
foreign occupants at those keys. Each adapter implements an explicit contract:

| Order | Owned projection | Deliberately not owned |
| --- | --- | --- |
| 1. ConfigMap | `data["app.conf"]` from config | Other keys, `binaryData`, unrelated metadata |
| 2. Deployment | Fixed UID-based selector and matching pod label, replicas, named application container image and port, config and Secret references, pod-template config digest | Status, unrelated containers, labels, annotations and API defaults |
| 3. ClusterIP Service | Same UID label selector and one named TCP port targeting the application port | Allocated addresses, node ports, status and unrelated ports |

Use a fixed, validated workload template; selectors and routing fields are
safety-critical. Reject incompatible selectors or routing rather than merging
unowned selector keys, adopting or deleting a resource. Derive the rollout
digest from the **observed current** config projection, never Secret contents.
Named list entries require keyed comparison and an ownership-safe conditional
write that preserves siblings. Do not generalize ConfigMap's sparse merge
patch to Kubernetes lists. Test defaulted values with an API server. No HPA
or second replica writer in this profile.

### Readiness and stale observations

* Database readiness requires a matching live identity and a `Ready=True`
  condition for its current generation. Secret readiness means a matching,
  live metadata identity only, not that credentials work. Request metadata
  only and keep values out of the model, diagnostics and status. Kubernetes
  read permissions can still expose Secret contents; the application must
  explicitly authorize this scope or choose a different recipe.
* Dependency events enqueue affected primary keys even on status-only changes,
  disappearance, replacement and retargeting. Reconcile resolves the current
  references again. An old UID never satisfies a pinned reference. A Pod's
  Secret volume is name-based: this gate does **not** pin what the kubelet
  later mounts. Do not use it as a credential authorization boundary.
* `Ready=True` means that the two dependencies passed, all owned projections
  match, and the observed Deployment has processed its current generation,
  all desired replicas are updated and available, and no old replicas remain.
  It does not certify network reachability. Report pause as `Unknown`, and
  unmet gates, blocked resources or rollout in progress as `False`, with a
  stable, bounded reason. Observation errors do not mint fresh status.
* Patch only the primary's `Ready` entry through `/status` with the observed
  UID and resource version. Preserve other entries and `lastTransitionTime`
  unless the condition status changes. Persist a new reason or observed
  generation even when status is unchanged. Consumers must compare
  `observedGeneration` with the current primary generation. A child or
  dependency can change without changing that generation.
* The API server checks **the object being changed**. It cannot atomically
  check another object's readiness, deletion or approval. A request already
  sent can land after a dependency changes. If that is unacceptable, require
  a receiver that enforces the condition at acceptance, or reject the recipe.
  See [0035](0035-freshness.md) and the [delayed request model](../../examples/kubernetes/deletion/gate.gt).

### Cleanup and longer workflows

Do not add a finalizer to the example just to exercise a library. For a second
fixture with non-GC cleanup, persist the controller's finalizer **before**
creating the obligation. Bind a durable operation key to the primary UID and
exact external target. When deleting, observe or resume only that obligation;
keep the finalizer on errors, lost replies or pending deletion. Release only
our entry after authoritative completion. A successful DELETE is not completion.
Absence is sufficient only if a delayed create cannot resurrect the obligation;
require fencing or a terminal provider receipt where that assumption fails.
Reject configurations in which the only cleanup wake depends on a resource
that can disappear first.

`Workflow` separates durable intent, submission, acceptance and observation;
`Retry` distinguishes a watch wait, a bounded timer, retryable error and a
terminal reason with a recovery trigger. `Deadline` treats equality with the
deadline as expired and rechecks after interference. `Lease` requires an
epoch enforced by the receiver for exclusive effects; a lease read is not a
fence. `Approval`, `Rollout` strategies beyond observing the built-in Deployment
rollout, and arbitrary `ExternalResource` providers need separate authority
and recovery contracts. They are not implicit extensions of this recipe.

## Integration contracts and sequencing

| Stage | Owner and boundary | Exit criterion |
| --- | --- | --- |
| M1 | `internal/recipe` pure `Identity` and `Condition`; `controller/` typed status adapter | Delayed V1 probe never becomes V2 success; concurrent status edits survive; current status causes zero writes. |
| M2 | Dependency classifier and typed watch/index registration | Missing, pending, replaced and unreadable are distinct. Status-only readiness and retargeting wake the right primary. |
| M3 | Per-kind projection and effect registrations behind the existing generator | Each child can be created, repaired and left quiet; defaults, unrelated fields and foreign occupants survive. |
| M4 | Optional finalizer policy and one concrete cleanup adapter | Deletion with a missing database still completes; restart, lost reply and delayed create cannot authorize early release. |
| M5 | `internal/recipe` composition, `cmd/go4t` publication and `controller/example` WebApplication | Four local laws, no handwritten reconcile code; one manager drives the whole graph to Ready, drift repair and deletion. |
| M6 | Durable workflow, retry, deadline and fenced lease contracts | Replay withdrawal, expiry, restart and lost replies against an enforcing receiver and a deliberately unfenced negative control. |

[Finite record synthesis](0040-finite-record-synthesis.md) can proceed alongside
M1–M4. It is required for the M5 author surface, not for writing ordinary
checked library functions. Keep Kubernetes dependencies in the nested Go
module. Before parallel implementation, commit the concrete action, binding,
projection ownership and wake contracts for that stage. One integration owner
controls the planner, generated ABI, CLI and end-to-end acceptance.

## Implementation contracts

The composition is a closed, versioned profile. The four directives above
are mandatory and unique; reject additional effect registrations. The
Database uses `Status.Conditions`. References have `Name string` and `UID`
(string or `types.UID`). `controller/webapp/contract.go` and
`internal/recipe/web_types.gtinc` define the runtime and generated ABI.

* **Planner and integration:** `internal/recipe/policy.go` routes WebApplication
  sources to `webProfile(file *ast.File) (profile, error)`. The
  integration owner composes `intent(o Observation) Intent` with
  `decide(f Facts) Decision` and mandatory laws, then calls
  `webBinding.connect(codegen.GeneratedPackage) error`. `NoReason` is not
  a condition. `Healthy`, `Unhealthy`, `Indeterminate` mean True, False,
  Unknown. `Synchronized` is the only success reason. A closed graph has
  the primary, Database and Secret inputs and three same-key children.
* **Go adapter:** `internal/recipe/web_binding*.go` owns
  `parseWebBinding(file *ast.File) (webBinding, error)` with fields `pkg string`
  and `pos ast.Pos` (binding location), directive validation and `connect`.
  It reuses package checking in `binding.go`. It emits `Reconciler{Client: c}`
  with the same methods as 0038, converting by constructor identity.
* **Observation and execution:** `webapp.Binding[P,D]` implements
  `Reconcile(context.Context, client.Client, ctrl.Request) (ctrl.Result,error)`
  and `SetupWithManager(ctrl.Manager, reconcile.Reconciler) error`.
  Follow `ReadDatabase`, `ReadSecret`, `ReadChildren` at most once each.
  Compute condition drift for a terminal plan and ask the planner again with
  `StatusChanged` set before applying any action. Requeue after `Publish`.
  Status patch preconditions bind the observed UID and resource version.
* **Projections:** `webapp.ObserveChildren(context.Context, client.Client, Target)
  (*Children,error)`, `(*Children).Classify(*Facts)` and
  `(*Children).Apply(context.Context, client.Client, Action) error` own the
  three snapshots, rollout observation and guarded writes. The named
  container is `app`, port `http`, UID selector `go4t.dev/owner`, digest
  annotation `go4t.dev/config-digest`. Mount `app.conf` and the bound Secret
  as read-only volumes. Child labels and condition reasons carry no secrets.
* **Finalizer and workflow:** the separate `controller/finalizer` fixture uses
  `controller/workflow.Receiver` with a stable immutable target derived from
  the primary UID. `Closed` is a durable tombstone even when Close wins before
  Apply. A persistent, local transactional receiver models a provider, not
  a claim about third-party APIs. Its authoritative clock, current epoch,
  withdrawal and idempotency check are enforced at acceptance. The finalizer
  obtains `Provider.Current` only on the live path and never relies on a
  live dependency for cleanup. `workflow.Open(dir string, now func() time.Time)
  (*Store,error)` supplies a local provider with `Authorize(context.Context,
  Grant) error` and `Revoke(context.Context, Key) error` separate from
  reconciliation. The WebApplication profile
  does not acquire these powers.
* **Acceptance:** `controller/example` owns typed WebApplication and Database
  fixtures, policy in `policies/web/policy.gt`, generated `web` package,
  manager and cluster tests. The exploration fixture imports that generated
  policy rather than copying the planner. `internal/synth` owns 0040 and has
  no controller dependency. No new root module dependency.

## Verification and alternatives

Reject duplicate projection writers, unknown operations, incompatible field
paths, cyclic creation prerequisites, unsupported cleanup contracts and waits
with no wake source before emission. Derive watches and required verbs from
the same bindings. A declared grant requirement is not permission to install
RBAC. Preserve source locations for conflicting application and library rules.

1. **Pure decisions:** recheck original laws and the library's mandatory laws
   on the composed source before Go generation. Test the exported decisions
   against independent tables. Require positive paths as well as rejection.
2. **Sequences:** reuse [explore](0029-exploration.md) and separate induction
   laws. Model observations, durable world, in-flight requests and replies
   separately. Include restart, stale read, UID replacement, spec update,
   dependency loss, dropped reply and deletion. Start from the existing
   [generation](../../examples/kubernetes/generation/ready.gt),
   [replacement](../../examples/kubernetes/replacement/pod.gt) and
   [finalizer](../../examples/kubernetes/finalizer/cleanup.gt) examples.
   Mutate deletion to wait for Database and require a reachable state with
   pending cleanup but no enabled cleanup action or valid wake. Model a
   successful path as well. A reachable success is not universal liveness;
   eventual convergence assumes stable intent, fair delivery, eventual cache
   visibility and responsive dependencies. `explore` does not prove fairness.
3. **Effects:** use envtest for stale writes, status subresources, field
   preservation and manager recovery. Use disposable Kind for a real rollout,
   Service allocation and garbage collection. Measure client calls separately
   from HTTP requests ([0032](0032-refinement.md)). Require at most one mutation
   per pass and zero mutations at a fixed point.

A scaffold duplicates protocol code. A single synthesized world table grows
with every child and cannot make I/O atomic. Independent controllers per
library create competing writers. Prefer checked small decisions, one planner
and explicit Go adapters. Keep the existing Go shell when a required effect
cannot meet this contract.

## Observed results

The [Go decision test](../../controller/example/web_contract_test.go) covers
172,800 combinations of five Boolean facts, two five-way dependencies and
three six-way child observations. In envtest 1.37, first publication needed
seven client reads: the normal six plus the unstructured primary so adding
`Ready` cannot erase unknown sibling status fields. A stable eligible pass
used six reads and no writes. The manager test exercised status-only changes,
retargeting, foreign occupants, recovery and metadata-only Secret requests.
On Kind 1.36.1 the [rollout test](../../controller/example/web_kind_test.go)
observed a new Ready Pod after a config-only update, preserving Deployment
and Service identities and the allocated Service IP. Removing the Database
first did not prevent garbage collection. The unowned Secret survived.
The separate [external cleanup fixture](../../controller/finalizer/envtest_test.go)
uses the checked-in generated policy so clients can import the finalizer
package without a build-time dependency on the compiler.

| Finite model | States checked by `explore --invariant safe` | Negative queries |
| --- | ---: | --- |
| [Generated planner](../../controller/example/model) | 33,022 | `neverReady`, `atomicWithdrawal`, `byName` |
| [Finalizer](../../controller/finalizer/model) | 748 | `deadlockMutant`, `neverCleaned` |
| [Receiver](../../controller/workflow/workflow.gt) | 3,320 | `unfenced` |

All three closed their reachable sets. Each negative query found a witness;
replaying it against `safe` gave `TESTED`. In particular, withdrawal between
send and acceptance is possible for Kubernetes child writes, while the local
receiver rejects a superseded grant at acceptance. These are different
contracts, not contradictory proofs.
