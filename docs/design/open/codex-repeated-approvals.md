# Investigation: repeated Codex approvals

Status: UI race reproduced and fixed, 2026-12-04; Ada's review passed.
Validation uses deterministic local tests only; no live calls.

## Captured occurrence

Read the supplied 43 MB log in place at
`/home/german/Development/coderoom-log/pova/agent-1796245390.log`.
No copy or complete raw fixture was added to this repository. For the reported
reason “Allow the final full ETL check after the report derivation fix?”:

| UTC, 2026-12-04 | Event |
| --- | --- |
| 13:46:40.564 | Bill initialize reports Codex 0.174.0 on Linux. |
| 13:58:32.836 | One command approval, RPC ID 12, for `make check-etl`. |
| 13:58:46.699 | One outgoing response for ID 12, decision `accept`. |
| 13:58:46.700 | Backend `serverRequest/resolved` confirms request ID 12. |
| 14:01:51.774 | Approved command item completes with exit zero. |
| 14:02:00.127 | Owning turn completes. |

Thread: `01a2414e-9c46-7a23-afa7-1410d85e064f`; turn:
`01a24150-67a3-7a70-8311-35aab548c52a`; item:
`exec-c9fb57f2-219f-4cc4-88d8-104860e38174`.
The approval is at log line 74033 and item completion at line 75927.
No further Bill approval request appears between this request and turn completion.
This occurrence is not a backend approval retry loop. It is also not a run of
the repository-pinned 0.163.0 backend used in the earlier shell validation.

The transcript shows one review digest and matching human acceptance, followed
by two `approval is not active` errors. That exact error originates in the
interpreter's `ResolveApprovalChoice`, before Session or a backend response.
The wire log cannot establish when local panels reopened, which input generated
the extra operations, or when the UI consumed settlement.

## Implementation findings

The deterministic UI regression reproduces the suspected ordering through the
real room key, confirmation, decision and interpreter resolution path. Restoring
the original submission-time ID reset makes
`TestApprovalSubmissionIgnoresQueuedSnapshot` fail with A reopened. With the fix,
the queued snapshot leaves A hidden, settlement clears its presentation, exactly
one Session resolve command is issued, and a distinct B displays normally.

The UI now retains the presented approval DTO until authoritative clear or
replacement. Its ID supplies presentation identity; the retained data also lets
the UI restore the prompt when enqueueing fails. Asynchronous resolution failures
carry the originating approval ID and restore only a matching presentation.
This replaces the old ID-only field rather than adding a second identity or a
pending-decision cache. Session remains the decision authority.

Delayed Enter and Escape messages can otherwise read B's selection after A-to-B
promotion. Confirm, cancel and final decision messages now carry their originating
ID, with guards at both room and parent boundaries. Deterministic tests cover
both delayed input and the later decision-message promotion window. Ctrl+C uses
the same identified cancellation path.

Staged-composer verification also reproduced a second-clear bug: confirmation
restores the staged composer, then settlement used to clear the hidden prompt
again and reset input mode to ordinary compose. `ClearApproval` now leaves an
already hidden prompt alone. The room regression fails without this guard.

Validation covers submission followed by stale snapshot and settlement, distinct
successors, withdrawal and mismatched clear, immediate shutdown/enqueue failure,
asynchronous failure, stale failure after promotion, and staged composer
restoration. Existing interpreter tests cover failed Session execution, offered
choices, resolution/withdrawal and shutdown. No adapter or Session queue behavior
changed, and no backend deduplication or acceptance cache was added.

Checks: focused `go test ./internal/ui/... ./internal/interpreter/...`, targeted
approval tests with `-count=1`, `make pre-commit` (lint and all unit tests with
the race detector), and `git diff --check`. The Snap toolchain required running
the full pre-commit check outside the sandbox.

Ada's review found no blocking correctness or structural issues. Retaining one
presentation DTO supplies both identity and failure recovery without introducing
a second decision owner. Request identities cross both asynchronous input
boundaries; mismatched failures cannot restore a successor's predecessor.
The idempotent room clear preserves restored composer state on settlement.
Independent review checks passed: uncached UI/interpreter package tests and
`git diff --check`. No production changes or live calls were made during review.

## Original presentation race analysis and handoff

Observed code in `internal/ui/update.go`: `handleApprovalDecision` sets
`activeApprovalID` to zero immediately after enqueueing resolution. Enqueue
success is not settlement. `presentInterpreterSnapshot` reopens any non-nil
approval whose ID differs from `activeApprovalID`. Consequently, an already
queued snapshot containing the just-submitted approval can reopen its panel.
Further queued snapshots can repeat this after another submission. Eventually
the authoritative nil snapshot clears the reopened panel. This sequence fits
the report, but UI event timing is not recorded in the supplied wire log.

Recommend a deterministic UI regression before production changes: present A,
submit its choice through the real room confirmation path, deliver a queued
snapshot still containing A, then deliver settlement. A must stay hidden after
submission; the stale snapshot must not re-enable its input. Contrast with a
genuinely new B, which must display. Verify no second resolve operation is sent.
Existing Session-only clear tests do not exercise this ordering.

The smallest candidate fix is to retain the presented approval ID until an
authoritative snapshot clears or replaces it, rather than resetting it on
submission. Room already hides the panel on confirmation. Verify that this
single-owner presentation rule also handles immediate enqueue failure and
asynchronous operation failure; do not silently strand a still-live request.
Only add explicit pending presentation state if those concrete failure paths
require it. Session remains the decision authority, interpreter/room remain the
application projection, and the UI owns only presentation and input.

Also test delayed confirmation/cancellation messages across A-to-B promotion:
they currently carry no request identity and the final decision reads the
current active ID. If this can submit A's input for B, bind asynchronous input
to the originating approval ID, with a stale-input guard. Treat this as a
separate demonstrated race, rather than expanding the backend queue contract.

Verify settlement-versus-input, withdrawal, successive requests, staged-composer
restoration and shutdown with deterministic UI/interpreter tests. No backend
deduplication, decision cache, new worker, lock or live model experiment is
justified by this occurrence. Production implementation remains with the builder.

## Report and unknowns

The human reports multiple apparently identical Codex approval requests.
Accepting the first lets the model progress; later requests eventually appear
cancelled. Request kind, actual backend version, RPC identities and timing
were initially unknown. Similar presentation does not establish duplicate protocol work.

## Observed implementation

`internal/agent/codex/workers.go` drains stdout independently of approval
decisions. `enqueueApprovalRequest` copies the RPC ID into request details;
`approvalBufferWorker` buffers incoming requests, and `approvalLoopWorker`
handles them sequentially. Every received approval enters this path without an
identity check there. The listener receives the worker context, rather than a
context created for an individual tool item. Whether backend resolution or turn
termination invalidates pending requests must be traced from captured traffic
and the surrounding lifecycle before proposing a change.

Session evaluates each listener invocation. Human review enters its FIFO hub,
which allocates a new local ID. Resolution settles that head and promotes the
next live entry; cancellation withdraws it. Observers run outside locks. The
UI consumes the resulting approval state. Local queue IDs and backend RPC IDs
are different identities; the policy digest includes the RPC ID and raw data,
so it is not a command-equivalence key.

## Capture and classification

Use the existing CLI `--agent-log` facility with the currently affected launch
configuration. Do not change backend version or prompt while establishing the
first reproduction. Capture one occurrence: allow repeats to appear, accept
once, then wait without accepting the remaining requests. Note participant,
approval kind, exact choice, approximate acceptance time and whether other agents
were active. Preserve the full local log; share only the relevant reviewed
excerpt because raw protocol traffic contains prompts and tool data.

Build a timeline per participant process, thread, turn and item:

1. Incoming approval method, RPC ID, item identity, command/cwd or requested scope.
2. Outgoing response ID, decision payload and timestamp.
3. Item start/completion, backend resolution/cancellation notifications, and turn
   completion/failure or interruption, in observed order.
4. Visible approval promotions and settlements, using history and policy logs
   where available. Wire logging precedes writes, so an outgoing log entry alone
   does not establish a successful write or backend consumption.

Distinguish repeated wire requests with the same RPC ID, different RPC IDs for
the same item, new items executing similar commands, and a single wire request
displayed repeatedly. Also distinguish backend withdrawal from local cancellation
or a history label. Check response encoding and any subsequent protocol errors.

## Original capture plan (superseded by captured evidence above)

Recommend capturing existing evidence first; no new instrumentation, live probe
or production change is needed yet. If traffic contains one request but the UI
repeats it, trace Session publication and interpreter/room projection. If the
backend sends several requests, establish their identity and lifetime semantics
before choosing adapter handling or escalating a backend issue.

After classification, add a deterministic recorded/fake-peer regression for the
actual sequence. Verify one response per live protocol request, one local review
per admitted request, no stale promotion after authoritative withdrawal, and
preservation of separate requests for genuinely distinct operations. Include
accept-versus-cancel races, outstanding work at turn end and process shutdown.
Do not infer that cancellation stopped already-running tools. Any added state
must have one owner and explicit cleanup; callbacks must remain outside locks.

Do not suppress approvals by command text or cache prior acceptance: identical
commands can represent independent operations. Further bounded live validation
would require an agreed scope; the authorized deterministic production fix is
described above.
