# ADR 0034: Verify decisions without replacing production Go

Status: Accepted

## Decision

The ten-decision trial required 129 lines of boundary code for 98 lines of Go.
Keep the actual Go in production. Use isolated source snapshots for executable
comparisons, and separate typed extraction for source laws. Never call a passing
sample a proof. Only the checker owns law acceptance; automatic case search
must not assume the desired conclusion. No credentials, deployment or product
edits. Reuse ADR 0027 reports and generated runtime modules.

## Integration contracts

* `internal/revisions` owns Git resolution and comparison inventory. `Open(base, head, target string) (*Snapshot,error)`; `head == ""` means working tree, target is `.` or `./...` or a relative subtree. `Snapshot{Before,After string; Changes []Change}` with absolute snapshot roots, `Close()`; `Change{Dir,Name,Reason string}` relative to root, empty Reason iff comparable. Include additions and deletions as unsupported, account for changed helpers, never silently skip unknowns.
* `internal/gobridge` owns automatic same-package adapters for private fields. `Source(files map[string][]byte, name string) ([]byte,error)` emits an extra Go source in the original package exposing `Go4tReference` with mirror-shaped value records (capitalize each field), no unsafe. It is used for both Go/Go and Go/generated checks. Reject unsupported shapes; do not rewrite the original function.
* `extract` owns typed conversion. `Functions(dir string, names []string) ([]byte,error)` extracts multiple roots sharing one set of declarations. Existing `Function` remains the single-root operation. Preserve target int width, external constants and exact library operations. `std/string` owns `equalFold(a String,b String) Bool` and existing `trim`. Time operations use explicit observations, not silently truncated instants.
* `cmd/go4t/direct.go` owns sidecar checking: `checkDirect(inputs []string, fullTypes bool) error` handles local relative `go:` imports of annotated `//go4t:verify` declarations, using `extract.Functions`, existing loader and proof path. Other imports use the regular binder. No runtime imports or change to normal bindings.
* `cmd/go4t/tree.go` owns `runTree(command string,args []string) error` for analyze, recursive check and explore. Reuse `run` for individual go4t packages, `extract.Function` for annotated Go functions. Recognize `./...` and `dir/...` without descending into nested modules or generated output. Report exclusions, do not pass empty verification.
* `auto` is a contextual tactic, bounded search over normalization, cases and checked lemmas. Solver translation must reject unsupported constructs, not approximate. Document trust separately from ordinary reduction.
* Parent owns CLI registration, Git comparison engine, integration, evidence and docs. No change requires an application runtime dependency.
