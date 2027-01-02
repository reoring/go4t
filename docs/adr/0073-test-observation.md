# ADR 0073: Observe existing fake-client tests and amplify selected branches

Status: Accepted for experimental tools in v0.18.0.

## Context

A test that exercises a realistic input may only check the resulting state. Another test may check the exact delete options but only on a small fixture. Rebuilding both as a parallel model duplicates setup and lets a shared projection hide a mapping mistake. Prefer a temporary Go test overlay and independent observations. Never infer a universal Kubernetes requirement from a passing implementation.

## Decision

* `go4t observe DIR` is an opt-in local experiment on one trusted Go package. Discover direct controller-runtime fake builder chains in internal test files selected by Go. Attribute calls by function, file, line and concrete type within one compiled binary. Do not accept a saved contract from another build. A passing test with an explicit identity guard must fail at the same assertion when UID and resourceVersion are separately omitted from the candidate call. Only then compare other exercised calls at that site. This is a hypothesis about that site, not a proof of intent. Unsupported evidence is unknown. Test setup calls do not count as controller actions.
* `go4t amplify DIR --plan FILE` explicitly opts into compiling trusted local Go snippets. Reuse an existing initialization prefix, independently vary one case at a time, repeat the named operation, and check retained identity or withdrawal, deletion attempts, preconditions and peer preservation. No generated fixture or binding is its own oracle. Reject ambiguous anchors; do not synthesize expected behavior from the observed post-state.
* The observer owns detection, instrumentation and evidence; the amplifier owns plan checking and generation; the CLI owns temporary files, Go package selection, isolated process lifetimes and exit status. Neither feature edits the target or publishes its raw objects or logs. Test processes are **not** sandboxed. Run only disposable, repeatable tests, never with access to live services. No runtime dependency on go4t in the target module and no Kubernetes dependency in the compiler module.

## Consequences

Keep the law checker unchanged. Use ordinary Go tests as independent regression oracles. Require a positive run, calibrated omissions and a conditional missing precondition for observation; require both preservation and removal plus a missed removal for amplification. Test absence of evidence separately. A mismatch can be a legitimate conditional exception and needs review. Report execution evidence only, never exhaustive implementation verification. The earlier fixture planners and bidirectional binding experiments are not public dialects: retain the distinction between seeded and observed values, stable identity, and independent negative controls without a second fixture language.
