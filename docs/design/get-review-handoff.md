# Bill: ask the human when GET screening cannot approve

Update, 2026-12-06: the human subsequently agreed that redirect capability alone
must not prevent automatic approval of clean reported outbound data. The
[redirect screening handoff](get-redirect-screening-handoff.md) supersedes this
document's redirect-only review examples and zero-scan test expectations.
Findings, screening failures and genuinely incomplete input still ask as below.

Status: implementation handoff, 2026-12-06. The human requested this change and
the reproduction tests. This handoff specifies production work for Bill; Ada
has changed only the reproduction tests and documentation.

## Outcome

Automatic GET screening should approve eligible requests, otherwise ask the
human with an explanation. A possible leak is a reason for informed review,
not an automatic refusal. Preserve the existing human decline choice.

For example, Claude WebFetch for `https://documentation.finapi.io/webform`
must show a normal manual approval with an explanation that redirect
destinations cannot be validated. It must not silently return a refusal
attributed to the user. A scanner finding must show a possible-secret warning
with redacted finding information and let the human approve or decline.

## Read first and current evidence

Read AGENTS.md, `docs/code-review.md`, concept.md, architecture.md,
approval-presentation-contract.md and approval-policy-test-cases.md.

Relevant source:

- `internal/approval/get.go`, `gitleaks.go`, `policy.go` and their tests.
- `internal/session/approval_policy.go`, `approvals.go` and policy/settlement tests.
- `internal/agent/approvals.go`, Claude `approvals.go` and Codex approval adapters.
- `internal/room/approval.go` and interpreter/UI approval projection and tests.

The supplied backend log shows two WebFetch permission requests immediately
answered by coderoom with deny and the message `The coderoom user declined this
action.` It proves coderoom refused; it does not contain the application policy
reason. Current code explains the leading cause: Claude marks WebFetch
FollowsRedirects, installed-scanner validation declines before scanning, and the
adapter uses the same refusal message for policy and human decisions.

`TestApprovalPolicyGETDeclinesWithoutHumanReview` currently passes by reproducing
two old outcomes: redirect-capable GET declines with zero scan calls; a fake
finding declines after one scan call. Neither enters the manual FIFO. This is
characterization of the bug, not the desired acceptance test. No real leak or
actual finAPI redirect was established.

## Decision table

| Screening result | Required behavior |
| --- | --- |
| Complete clean scan | Automatic accept-once, unchanged |
| Possible secret finding | Manual review with redacted finding summary |
| Redirect-capable/dynamic/unvalidated input, size or decoding limit, suppression marker | Manual review explaining incomplete validation; do not claim a leak was found |
| Missing scanner | Manual review explaining screening is unavailable |
| Scanner discovery/profile/process/report failure or scanner-local timeout | Manual review explaining screening could not complete |
| Owning request/session canceled or backend gone | Existing cancellation/withdrawal; do not create a new manual prompt |

This changes all GET screening declines, including curl routed through command
evaluation. Do not remove scanner isolation, input limits, decoding bounds,
inline-suppression protection, report validation or process cleanup. Unsupported
HTTP methods retain their existing manual-review behavior. A human grant permits
the actual backend request once; coderoom does not execute a probe fetch.

## Smallest implementation

1. Change GET/scanner refusal outcomes to Review at their source, preserving
   stable reason codes and scanner identity. Avoid a Session-wide conversion of
   every Decline: that hides policy semantics and could affect unrelated rules.
   Keep the general Outcome contract unless removing an unused member is a
   clearly local consequence; do not refactor the policy architecture here.
2. Extend the policy result with minimal redacted finding metadata needed by
   the manual prompt. Recommend total finding count plus bounded, deduplicated
   scanner rule identifiers. Treat identifiers as untrusted display input:
   restrict their alphabet/length and omit malformed values. No raw Secret,
   Match, line content, report JSON, arbitrary Description or subprocess errors.
   A finding without usable rule metadata still asks with a generic warning.
   Keep report-size bounds; validate field types and distinguish malformed
   reports from valid findings without ever interpreting malformed data as clean.
3. Before entering `requestManualApproval`, enrich a local copy of the existing
   request's Presentation. Put a short policy warning in Explanation, preserving
   the adapter's original explanation; append bounded redacted finding details
   to supplemental Evidence. Static reason-to-explanation formatting belongs
   with Session's policy-to-request translation, not in each adapter or the UI.
   Reuse existing room composition, compact panels and full transcript export.
4. Preserve Details.Raw, Operation, options, backend request identity and the
   digest computed from the original evidence. Presentation is never policy
   input. If new metadata uses slices, detach it at retention boundaries; do not
   leak a mutable scanner report into queued requests or snapshots.

Suggested visible text:

- `Automatic screening could not validate redirect destinations. Review this request.`
- `Automatic screening detected a possible secret in the outbound request. Review before approving.`
- Evidence: `Scanner findings: 2; rules: github-pat, generic-api-key` (only when
  these identifiers were actually supplied and validated).

Finding details must not add secret values to logs, presentation or exports.
Existing original request evidence remains inspectable under its current
contract; do not replace it with a placeholder or copy extracted secret values
into a new warning. Never claim a match proves a real credential or exfiltration.

## Ownership and lifetime

Session remains the sole decision authority. Evaluate outside approval-hub
locks. A clean result follows existing automatic accept-once handling. A Review
result enriches the request once and joins the same manual FIFO; only activation
creates its retained manual history. The human's supported choice resolves that
entry; room updates the existing record by ID and participant alias.

Check owning context before manual admission. Scanner-local timeout while the
request is live asks the human; cancellation of the owning request does not.
Backend exit, participant departure, cancellation and shutdown withdraw queued
or active work using existing arbitration and cleanup. An already committed
choice remains committed if cancellation races with the adapter response; do
not invent execution success. Observers/callbacks remain outside locks.

The scanner owns killing/reaping its child and removing its temporary report
directory. The hub owns pending manual cleanup; adapters own response writes.
Shutdown must not wait for human input or leave scanner processes running.
No additional worker, queue, decision cache or UI-owned policy state is needed.

## Verification

- Rewrite/rename the Session reproduction test to expect one manual activation
  with the correct warning. Resolve it through the real FIFO in the observer.
  Table-drive human accept and decline for both redirect and finding cases;
  assert the returned choice follows the human. Redirect validation still makes
  zero scan calls; the synthetic finding makes one.
- Update GET, scanner, curl and installed-scanner integration expectations from
  Decline to Review as appropriate. Clean scans must still auto-approve without
  entering the FIFO. Missing scanner, invalid report, incompatible profile,
  timeout, decoding/suppression cases must not approve automatically.
- Add metadata cases for missing/malformed rule IDs, multiple/duplicate findings,
  bounded summaries, hostile fields and secret values. Verify new warnings,
  diagnostics and metadata serialization never contain synthetic secret text.
- Exercise Claude WebFetch normalization through policy/Session to the real
  adapter response using existing fakes where practical: human accept yields
  allow; human decline yields deny. No live model or HTTP call is required.
- Verify original explanation/evidence, unknown fields, options and identity
  survive enrichment, caller inputs remain unchanged, warning appears in the
  active panel and retained history/export, and terminal escaping is preserved.
- Reuse/extend cancellation, FIFO promotion, withdrawal, reentrant observer and
  shutdown tests. Include request cancellation during scanning and scanner-local
  timeout followed by manual review. Do not add a parallel lifecycle harness.
- Run focused approval/Session/adapter/room/interpreter/UI tests and required
  `make pre-commit`. Run integration-tag lint if those tests change. Run the
  scanner-only integration test when the installed executable is available;
  report it separately from fake tests. Follow Snap escalation instructions.
  Finish with `git diff --check`; leave staging and commits to the human.

## Scope and documentation completion

Update current GET policy tables and scanner compatibility descriptions to the
new behavior. Mark old automatic-decline decisions as superseded and update
the pending WebFetch/backlog wording in approval-presentation-contract.md.
Redirect interception remains a future automatic-coverage improvement, not a
prerequisite for manual WebFetch approval. Discuss any `docs/for-humans/` changes
with the human first.

Do not implement grants.tsv, automatic history #81, persistent audit #82,
domain allowlists or redirect interception in this change. Do not expand backend
choice/origin contracts solely to rewrite refusal wording: these policy cases
will now reach the human, so the existing human-decline message has the right
meaning on that path. Transport errors and missing listeners remain distinct
fallbacks outside this increment.
