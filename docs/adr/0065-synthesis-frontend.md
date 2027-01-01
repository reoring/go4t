# ADR 0065: Type and edit synthesis requests without executing them

Status: Phase 5.1 integration proposal, based on v0.17.0. The scalar and history experiments remain on the research branch. No solver, output option or proof rule is added here.

## Context and choice

The research frontend masked declarations, reparsed pieces and installed an arbitrary temporary function body. That gives tools different source locations and risks confusing a requested function with a definition. Instead extend the existing [finite input](0037-finite-law-synthesis.md) grammar and signature collection. A request is a single, import-free document. A request may be well typed but inconsistent, incomplete or impossible to synthesize. No such classification follows from opening or formatting it.

## Integration boundaries

- The parser owns the original file, comments and rune spans. `ParseDocument` returns the AST and whether a synthesis declaration was encountered, in one parse. `ParseSynth` accepts the same syntax. The ordinary parser rejects unresolved requests. Existing finite signatures remain bodyless `ast.FuncDecl` values; `AnyDecl`, `SpecDecl`, `InvariantDecl` and `RulesDecl` carry distinct roles. No new reserved words. A standalone `spec` may omit the package header.
- `internal/synth.CheckInput` owns the one-file contract and retains roles and provenance. It expands finite rows with the existing expander. For type checking only, each spec clause is a Boolean proposition over the written input binders and a local `result` of the return type. No invented runtime call or body. A guard may not reference `result`. A matching explicit signature may rename the binders by position. Proofs belong to their named laws, not to inferred clauses.
- `types.CheckRequirements` receives the standalone modules containing one bodyless entry signature and ordinary declarations. It checks types, guards and tactics but exposes a non-executable result, **not** a `types.Program`. Its private index can serve editor queries. Ordinary `types.Check` must not accept a missing body or synthesis-only declarations. Neither analysis nor editing checks proofs or invokes a solver for requests.
- The formatter prints the surface tree, not the type-checking view. Preserve comments, clause boundaries, explicit choices, repeated preconditions, groups and inline proofs. The language server isolates each request from its neighbors, including other requests with identical target names. Ordinary files continue to share their package. Do not reuse a stale index after an invalid edit or leak lowered names into the symbol list.
- CLI and integration tests own refusal by ordinary execution commands, compatibility with finite synthesis and cross-layer round trips. New selection policies and spec clauses must not silently enter the finite solver. Phase 5.2 owns implementation search, not this change.

## Consequences and acceptance

Check a reordered, guarded maximum specification next to an ordinary library and another synthesis target. Type errors must refer to the original token after UTF-16 conversion for LSP. A second formatting pass must not change the file. Refuse duplicate or incompatible signatures, missing or guarded `result`, an invariant as the only definition, and attempts to run an unresolved function. Check that a normal function named `spec` and the existing finite synthesis examples keep working without Z3. Do not import the research worktree into the build.
