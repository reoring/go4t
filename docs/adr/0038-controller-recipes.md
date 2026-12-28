# ADR 0038: Generate a reconciler from a reusable controller recipe and local laws

Status: Accepted (design). Depends on [finite law synthesis](0037-finite-law-synthesis.md).

## Context

Two controllers may have different rules for **when** to maintain a child but
identical rules for **how** to maintain it. Asking every author to specify
retries, identity checks and no-op behavior in laws would repeat both the code
and the mistakes. Asking a synthesizer to invent those rules would be worse:
“disabled” might mean pause, delete, or finish an in-flight operation.

The existing [drain shell](../../examples/node-drain-controller/controller.go)
separates observation, a generated Go decision and one action. The
[approval reconciler](../../examples/approval-controller/storage_approval_controller.go)
also shows the actual `controller-runtime` entry points. Both require authored
logic. Reuse these boundaries, not their application-specific defaults.

## Author experience

Start with one opt-in recipe, `OwnedConfigMap`. A project already has a
namespaced `Message` API and a manager. Its author binds these typed fields
and writes two laws. The binding below describes generator input, not new
go4t syntax or a Kubernetes resource to install.

```text
recipe        OwnedConfigMap
primary       example.org/messages/api/v1.Message
key           primary.namespace / primary.name
input paused  primary.spec.suspended : Bool
owned value   child.data["message"] <- primary.spec.message : String
```

```text
law maintain() { intent(false) == Maintain }
law suspend()  { intent(true) == Pause }
```

The recipe supplies `type Intent = Maintain | Pause` and
`synth func intent(paused Bool) Intent`. There is no user-written function
body, proof script, watch mapper or reconcile loop. Omitting `suspend` must
ask what to do for `paused = true`, not silently choose deletion or a no-op.
The small example could equally use a hand-written `if`; the benefit to test
is reuse of the controller contract, not shorter Boolean expressions.

Generation produces an inspectable, checked `.gt` library and its typed Go
exports, plus a project-specific reconciler with `SetupWithManager` and
`Reconcile`. The application registers it with its existing manager and
scheme. It still owns the API, deployment, RBAC and the decision to run the
controller. No controller framework in the compiler, new daemon, runtime
solver, implicit permission grants or generated CRD.

## Recipe contract and ownership

A recipe is a versioned library of **policy, bindings and effects**, not a
text template with an arbitrary action hook. Its definition is the single
source for the finite inputs, allowed intents, pure action function, required
laws, observation mapping, watch keys and permitted writes. Resolve fields
against the project's Go types and pin the library and controller-runtime
versions in the owning module. Reject missing or incompatible bindings,
unhandled actions and overlapping ownership within a generation unit. The
operator must ensure a single writer for the projection across deployments.

| Owner | Responsibility |
| --- | --- |
| Application | Select a recipe, bind API fields, state domain laws and provide a manager with the required permissions. |
| Synthesis core | Derive only `intent` from the local laws. Report ambiguity or contradiction in terms of the original fields. |
| Recipe's pure library | Define `step(intent, child) Action` once, with reusable safety and positive-action laws. |
| Recipe's Go library | Observe and classify resources, enforce identity and write preconditions, execute one bounded operation, handle errors and scheduling. |
| Generator | Specialize typed bindings and registration, check the composed policy, and connect the existing Go exports to the library. Never duplicate `step` in Go. |

The generator expands the local contract into the single-file input of
[0037](0037-finite-law-synthesis.md), then composes its ordinary output with
the recipe's ordinary go4t code. Preserve the source of every law in diagnostics.
Run `go4t check` on the whole specialization before emitting Go. Recipe laws
are mandatory, not overridable defaults. For example, prove `Pause` never
mutates, and prove the composed decision for an unsuspended primary and a
missing child is `Create`. These checks are separate from synthesis: a
coupled property of `step(intent(p), c)` is not a row constraint on `intent`.

## First recipe: one key of one owned ConfigMap

A primary and its child share a namespace and name. The child is disposable,
mutable, and controller-owned by the exact parent UID. No external effects,
status writes, adoption, explicit deletes or finalizers. Pause leaves an
existing child as it is; parent deletion relies on ordinary owner-reference
garbage collection, not on a promise that deletion has already finished.

`Reconcile` starts from the request key, not the event payload. A missing or
deleting primary ends this pass without writes. Other read failures return an
error. For a live primary observe the child; only `NotFound` means `Missing`.
Classify a present child with no matching controller reference as `Foreign`,
then an owned deleting child as `Terminating`, otherwise compare **only** the
owned key (absent is different from an empty string). Keep the exact objects,
UIDs, resource versions and message bytes in Go. The finite decision sees none
of their contents beyond the classified facts.

| Child observation | `Maintain` | `Pause` |
| --- | --- | --- |
| `Missing` | `Create` | `Noop` |
| `Foreign` | `Blocked` | `Noop` |
| `Terminating` | `Wait` | `Noop` |
| `Drifted` | `PatchKey` | `Noop` |
| `Current` | `Noop` | `Noop` |

* `Create` uses a fixed key and controller reference, never an upsert.
  `AlreadyExists` means re-observe, not take ownership. `PatchKey` binds the
  observed child UID and resource version at the API server and changes only
  that data key. Preserve unrelated data and metadata. Reject incompatible
  children such as an immutable child requiring a change; never recreate them.
* After a mutation return, then observe again. On conflict or an uncertain
  reply, retry through the queue from observation, not by replaying an old
  patch. No second write, tight retry loop or read-after-write assumption.
  `Blocked`, `Wait` and `Noop` perform no mutation. Read/write errors are not
  policy outcomes.
* Watch the primary and map ConfigMap changes by the same namespace/name to
  the primary key. `Owns` alone misses the removal of a foreign occupant.
  Use bounded mapping, including ownership changes; do not filter out data,
  deletion or metadata changes required for recovery. Declare the read/watch
  scope and child create/patch permissions explicitly; never request delete
  or force ownership as a fallback.

**Limit of the guarantee:** the API server can reject a patch to a replaced
child. A child precondition cannot atomically check a different object's
suspension, deletion or replacement. An already sent create may still land.
This recipe promises reconciliation from observations, not instantaneous
revocation. If an operation must never be accepted after withdrawal, require
an enforcing receiver or reject that recipe. A watch or another read is not
such a fence. See [stability across interference](0035-freshness.md).

## Implementation contracts

Use `go4t controller FILE.gt -o DIR` from the consuming Go module. The file
contains `package NAME`, the following directive and local intent laws only.
The selector names are Go field paths; the first is the Boolean input, not
necessarily a suspension flag. The key and namespace of the child are fixed.

```text
//go4t:owned-config-map example.org/messages/api/v1.Message Spec.Suspended Spec.Message message
```

* The compiler integration owns typed field validation, composition, generated
  `policy.gt`, Go exports and the generated `Reconciler{Client: c}` in package
  `NAME`. Its `SetupWithManager` and `Reconcile` delegate to the library.
  The pure export is `Decide(input bool, child Child) Action`.
* The isolated module `github.com/reoring/go4t/controller` owns
  `ownedconfigmap.Binding[T]` and its methods
  `Reconcile(ctx context.Context, c client.Client, req ctrl.Request) (ctrl.Result, error)`
  and `SetupWithManager(mgr ctrl.Manager, r reconcile.Reconciler) error`.
  No Kubernetes dependency enters the compiler module.
* `controller/example` owns two independent API specializations, typed
  fixtures, and manager/API-server acceptance. Generation uses
  `go run github.com/reoring/go4t/cmd/go4t controller ...` via `go generate`.
  The integration owner verifies both modules after all slices land.

## Verification and adoption criteria

1. Check the two local laws, the reusable action laws and the composed laws.
   Enumerate all ten classified inputs against the table through the emitted
   Go API. Removing a law, adding a conflicting law, changing the action for
   a foreign child or swapping the Boolean binding must each fail at the
   appropriate layer, not merely fail to compile.
2. Drive the generated reconciler with a lagging reader and recorded writes.
   Cover read failure versus absence, unchanged input with zero writes,
   unrelated keys, pause with drift, ownership loss, restart after a lost
   create reply, and deletion while suspended. No stale retry may adopt or
   overwrite a replacement.
3. Use a real test API server for UID/version races, conflict handling and
   manager watches. Start with a foreign child, delete it, observe creation,
   introduce drift, observe repair, then verify quiescence. Test garbage
   collection separately on a cluster running the garbage collector; an API
   server alone cannot demonstrate it.
4. Instantiate a second API with different local policy without copying the
   loop or changing the compiler. If the common part is only registration
   boilerplate, keep the [ordinary decision template](../../examples/go-decision-template/README.md).

## Observed consequences

[Message](../../controller/example/policies/message/policy.gt) and
[Banner](../../controller/example/policies/other/policy.gt) each use one binding,
two laws, no handwritten proof and no application-specific reconcile code.
They interpret opposite Boolean values as `Maintain`. The Go export tests
cover all twenty decisions; a current Message takes two client reads and no
writes. These counts are client calls, not HTTP requests.

The [API-server tests](../../controller/example/envtest_test.go) passed with
envtest 1.37, including separate stale-version and UID rejection, watch-driven
recovery after a foreign occupant disappeared, drift repair and quiescence.
The [garbage-collection test](../../controller/example/kind_test.go) passed
on Kind with Kubernetes 1.36.1: deleting the paused primary collected its
child without a running reconciler and left an unrelated ConfigMap intact.

## Alternatives and extension boundary

A scaffold leaves every project maintaining its own retry logic. A universal
operator DSL would have to infer ownership, readiness and destruction from
schemas that do not encode them. Prefer a small set of reviewed recipes. A
status condition publisher, a dependency gate and external cleanup are
separate candidates: each needs its own authority, wake-up and recovery
contract. Never make a new effect available to an existing recipe merely by
adding it to a library. For a controller with custom side effects, keep a
hand-written Go shell and synthesize only its finite decisions.
