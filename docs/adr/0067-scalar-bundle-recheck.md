# ADR 0067: Publish and recheck a frozen scalar implementation

Status: Phase 5.3 integration, not a release. Extends the [scalar engine](0066-checked-scalar-synthesis.md) and follows [verification boundaries](0036-verification-boundaries.md).

## Context and alternatives

Ordinary `check` verifies the program it sees. Deleting an entire law can still leave a valid source file. Re-synthesizing the input would check a possibly different function, particularly with `any`. A digest computed by the writer does not establish semantic correctness, provenance or identity with a previously accepted selection.

Accept a versioned review directory explicitly and keep the original input separate. Reconstruct obligations from the typed original and the **saved** body, then compare the regenerated evidence, never the other way around. Keep `synth -o`, finite planning and native comparison independent of this path. Generation and verification are explicit commands; neither happens on ordinary builds or editor requests.

## Ownership and contracts

- `internal/scalarsynth.Recheck(ctx, input, depth, source, ir, spec)` verifies the selected scalar function without calling the learner, enumerating implementations or substituting a different choice. Only the supported, bounded, pure grammar may be decoded. Reconstruct definition, uniqueness where required, derived-spec equivalence and premises, statement preservation, authored proofs, independent claims and agreement with the decoded IR. Use the same gate implementations on both paths. Do not pass a review directory to the module loader. Return freshly discharged obligations only on complete success.
- `internal/scalarbundle` owns profile `scalar`, report version 2, fixed artifact names, strict metadata and deterministic SMT-LIB rendering. One entry per native source proof gate and discharged obligation. Regenerate all required claims, including conditional ones, rather than iterating a user-supplied list. Compare exact input and artifact digests. Reject unknown versions, missing fields and noncanonical role sets. Saved solver text is data, never executable input. A read-only recheck returns fresh JSON, including the checker identity distinct from producer metadata. No trusted signature is implied.
- The command owns flags, bounded snapshots and publication. `--bundle NEW_DIR [--depth 0..3]` and `--check-bundle DIR` are mutually exclusive; neither combines with finite or native options. Use the existing review staging path. Publish a complete nonempty directory once, never merge into an existing directory or follow a link from a bundle. Reject extra files and path aliases. On a failed gate or destination conflict, discard only the private stage. A recheck never writes to the bundle.

## Acceptance

Check maximum and a second legal choice on a copy outside the generating module; call the normal Go export from a consumer module. Reject a different input, an older schema, an incomplete manifest, changed proofs and guards, stale SMT evidence, a substituted IR and a weakened derived spec even when affected digests are updated. Check conflicting flags, missing Z3, concurrent creation and interrupted staging. The generator and verifier may run under different binaries; consumers needing a particular approved behavior retain the approved source and IR digests separately. No general proof about the backend or external resources follows.
