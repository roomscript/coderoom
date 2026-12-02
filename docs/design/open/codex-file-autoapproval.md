# Codex file autoapproval evidence gap

Status: implemented, 2026-12-02. Correlated complete absolute targets now reach
policy; grant-root requests and incomplete evidence remain manual. See the file
decisions in `../approval-policy-test-cases.md` for the pinned contract evidence.

## Problem and observed behavior

Previously, Codex file edits always reached policy with `FileOperation{Write: true}` and no
validated targets. `enqueueApprovalRequest` copies correlated `item/started`
changes into `ProposedChanges` for presentation only. `evaluateFiles` therefore
returns `policy.evidence_incomplete`, even when the approval preview shows the
complete edit. `TestFileApprovalIdentityAndCleanup` originally preserved this
behavior; this is an adapter capability gap, not a failure of policy dispatch.

The recorded 0.163.0 `approvals-file-change` transcript contains an absolute
file target in `item/started`, followed by an approval request with the same
thread, turn and item IDs and null `grantRoot`. It demonstrates an available
source of target evidence. The reported example alone does not establish its
raw target paths, correlation or grant scope, so approval of that exact request
cannot be guaranteed from the rendered preview.

## Recommended boundary

Keep the policy evaluator and Session FIFO unchanged. Validate protocol evidence
in the Codex adapter before constructing a complete `FileOperation`.

1. Retain the wire change list in the existing stdout-owned evidence cache.
   Preserve `kind.move_path`, which `fileChangesFromWire` currently drops.
   Derive display changes from that same list; do not introduce a second cache.
2. At approval admission, require exact nonempty thread/turn/item correlation,
   a nonempty valid change list, supported add/delete/update kinds and known
   targets for every entry. Include both source and destination for moves.
   Reject malformed/unknown kinds or invalid move combinations as incomplete;
   never accept a partially extracted target list.
3. Initially require absolute nonempty targets. Relative targets remain review
   until their base is established by backend evidence; the Session project-root
   fallback is not evidence of Codex's current directory. Empty/NUL paths remain
   incomplete. Policy still validates containment, traversal and file properties.
4. Require null/absent `grantRoot` for automatic approval. A supplied grant root
   requests additional authority and must remain manual even if the listed edit
   targets pass. Do not treat the grant root as a target or drop its semantics.
5. Only after complete validation, populate `Paths` and `AllTargetsKnown=true`.
   Keep `ProposedChanges` as display evidence, raw approval parameters intact,
   and reuse existing policy checks for all extracted targets. No automatic
   session-wide grant: Session continues to return one-time accept only.

This changes adapter normalization, not trust in arbitrary rendered diffs.
Removing the completeness guard in policy would also approve unrelated partial
operations and is unsuitable. Parsing paths from diff text loses typed move
information and is unnecessary.

## Ownership and lifetime

The stdout reader remains the sole cache owner. Item start installs evidence;
item completion deletes it; turn completion/failure and reader exit clear it.
Admission makes a detached operation snapshot before queuing. Later cleanup
cannot change policy inputs or a pending preview. Missing or already cleaned-up
evidence requires review. Post-request patch updates must not mutate an admitted
request or retroactively authorize it.

The existing approval worker owns evaluation and response. Review enters the
Session human FIFO; automatic approval bypasses it. Existing cancellation,
settlement arbitration, backend failure and shutdown behavior remains in force.
No new goroutines, locks or callbacks are needed; observers remain outside locks.

## Implementation and acceptance criteria

- Update `file_approvals.go` cache data and add a small target-validation helper;
  use it from `workers.go` at admission, including the grant-scope guard.
- Replace tests that require every correlated file edit to stay incomplete with
  table-driven tests for valid additions, updates, deletions and moves; missing,
  mismatched, empty, malformed and unknown evidence; relative targets; and grants.
- Exercise protected, ignored and outside-project move destinations through the
  real evaluator: every target must pass, otherwise review. Include ordinary
  contained edits yielding `file.project_contained` and one-time accept.
- Extend recorded transcript coverage to validate target extraction as well as
  presentation. Retain snapshot, item/turn cleanup, reader-exit, cancellation and
  response-vocabulary checks. Add a policy-to-Session assertion that eligible
  edits bypass the manual listener while incomplete requests still enter it.
- Run focused Codex, approval and Session tests, repository required checks, and
  `git diff --check`. Update the file-decision section of
  `approval-policy-test-cases.md` when implemented.

Before enabling extraction, verify the pinned backend's wire contract for
exhaustive preapproval changes and move semantics. Recorded additions establish
ordering and correlation but do not alone prove every operation variant. If a
variant cannot be established, leave that variant manual. No runnable spike or
production implementation was included in the original proposal. The implemented
adapter and tests now cover all four verified variants.
