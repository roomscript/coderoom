# Approval policy: implementation and validation

Status: shell and local GET validation implemented, 2026-11-12. Presentation
redesign remains separate. `internal/approval` evaluates one typed operation;
Session translates its explicit Approve, Decline or Review result into backend
choices. Review enters the existing FIFO human queue. Automatic approval is
always once, never a session-wide backend rule.

## Implementation map

- `internal/agent/approvals.go`: sealed file, command and HTTP operation values.
  Adapters retain full raw requests independently from shortened display text.
- `internal/approval/policy.go`: evaluation dispatch and stable redacted results.
- `files.go`, `ignored.go`: existing containment and protected/ignored
  write behavior, including hard-link restrictions, unchanged by shell work.
- `shell.go`, `shell_read.go`, `shell_git.go`: mvdan Bash AST parsing, literal
  arguments, complete branch validation, cwd propagation and local execution facts.
- `get.go`, `gitleaks.go`: outbound-input screening and bounded local scanner.
- `internal/session/approval_policy.go`: backend choice mapping,
  reason/version/config audit, cancellation and the existing approval listener.

Default application construction enables this policy with the project root.
There are no shell/Git trust switches that leave the feature permanently off.
The evaluator never runs a candidate command, performs an expansion or sends a
candidate HTTP request. It runs only fixed Git metadata queries and Gitleaks.

## File decisions

Require all targets, project root and cwd. Resolve symlinks and nearest existing
ancestors for new writes; reject traversal and project escapes. Existing targets
must be regular files. Existing writes need a known single hard link. Approval
decisions do not depend on participant role; independently configured capability
enforcement is unchanged. Protected names (AGENTS.md and .git components,
case-insensitive), ignored writes and failed ignore checks
retain their existing review behavior. Reads do not gain new protected-path
restrictions. Session fills only missing file cwd; it never invents shell cwd.

Codex file approvals use the stdout-owned `item/started` change list only when
nonempty thread, turn and item IDs match exactly. Every change must have an
absolute nonempty NUL-free target and a supported add/delete/update kind. Updates
with `move_path` validate both source and destination; add/delete moves, partial
lists, relative paths and supplied `grantRoot` remain manual. Admission detaches
targets and display evidence before queueing. Item/turn completion and reader
exit discard cached evidence. Eligible edits approve once, never for the session.

The pinned 0.163.0 backend's `core/src/tools/handlers/apply_patch.rs`
(`execute_verified_patch`) emits the complete verified action before approval;
`core/src/apply_patch.rs` (`convert_apply_patch_to_protocol`) preserves all
add/delete/update entries and update destinations. These are upstream paths under
`codex-rs` at tag `rust-v0.163.0`. Streaming patch updates are presentation only
and do not replace admitted evidence. Recorded approval coverage also verifies
absolute target extraction from the preapproval item.

## Supported shell grammar

Parse at most 128 KiB and unwrap at most eight literal shell wrappers. Support
pipelines, lists, && and || only when all executed branches are covered. Even a
branch that looks unreachable must pass. Reject assignments, substitutions,
variables, globs, loops, functions, redirections, background jobs, negation and
unsupported constructs/options. Single-quoted metacharacters remain text.
Conservative literal parsing also rejects unquoted backslash escapes, braces,
tildes and equals expansion syntax; unsupported does not mean dangerous.

Track successful cd across &&. Pipeline directories do not escape their child
shell. If OR or a following list statement could see different cwd states,
require review. Existing directories must resolve inside the project. File
operands must resolve to contained regular files; ls also permits directories.
Recursive directory traversal is unsupported.

| Command | Supported arguments |
|---|---|
| cat | -n, -b, -s, --, contained files; no files means stdin |
| grep | -n, -i, -q, -F, -E, -v, -c; -e literal pattern; --; contained files |
| ls | combinations of l, a, h, t, d, 1; --; contained files/directories |
| head | -n followed by a positive integer up to 100000; --; contained files |
| echo | literal arguments; no leading option or backslash interpretation |
| cd | exactly one literal contained directory, no options |
| git status | --short, --porcelain, -- followed by contained paths |
| git diff/show | --stat, --cached, --staged, --name-only, --name-status, --no-ext-diff, --no-textconv; -- followed by contained paths |
| git show | additionally HEAD and HEAD:contained-file |

Unknown Git revisions/options require review. This is deliberately an explicit
subset, not a claim about every read-like Git command.

Executable lookup must resolve to installed utilities under /usr/bin, /bin or
the system coreutils directory /usr/lib/cargo/bin/coreutils, with regular,
non-group/world-writable targets. A project executable named cat does not pass.
Shell builtins are handled explicitly. BASH_ENV, ENV, CDPATH, exported shell
option/trace variables and imported Bash functions
prevent automatic shell approval. These are local facts inherited by backend
processes, not an attestation of arbitrary backend-specific environment changes.

Git configuration is queried with a fixed bounded `git config --null --list`,
not a candidate invocation. Reject fsmonitor, pager, diff, filter and alias
configuration capable of invoking helpers. Unknown GIT_* and pager environment
changes require review; the ordinary installed `cat` pager is accepted. Metadata
output and time are bounded. This intentionally also reviews some harmless Git
configuration rather than interpreting arbitrary helpers. Backend sandboxing
still governs optional Git index refresh writes and evaluation/execution races.

Supported wrappers are sh/bash -c with exactly one literal body, and bash
--noprofile --norc -c. For zsh, support only -f -c and the common literal-command
grammar, with both known system zshenv locations absent or comments-only. Zsh
startup code, login wrappers, unknown flags and positional arguments require
review. Never drop flags or treat zsh-specific expansions as Bash literals.

## Required examples covered by tests

| Outcome | Command |
|---|---|
| Approve | ls -la docs |
| Approve | cat docs/design.md \| head -n 20 |
| Approve | git status --short; git diff --stat; echo done |
| Approve | cd docs && ls && head -n 20 design.md |
| Approve | /bin/sh -c 'git status --short && git diff --stat' |
| Approve | echo '$(rm -rf .)' |
| Review | ls; rm -rf docs |
| Review | git diff && git push |
| Review | echo ok \| sh |
| Review | git diff --output=/tmp/change.patch |
| Review | echo "$(cat ~/.ssh/id_ed25519)" |
| Review | outside-project reads, escaping symlinks, unsupported wrappers |

Markdown pipe escapes are presentation only. Fixtures use actual pipelines.
Filesystem/environment fixtures establish positive facts; Session tests also
exercise all six approval examples through WithApprovalPolicy, without a
permissive test-only policy or scanner configuration.

## GET algorithm

Check installation on each GET. Missing Gitleaks means Review
(get.scanner_missing). Installed and successfully clean means Approve once
(get.scan_clean). Findings require review (get.secret_detected). Launch errors,
unsupported scanner capabilities or malformed reports require review (get.scanner_error); bounded
scanner timeout requires review (get.scanner_timeout). Incomplete/dynamic data
and size/decode limits require review (get.validation_incomplete).
Cancellation is separate: Session returns no stale decision.

Screen the reported URL and all explicit headers/body inputs. This fulfills URL
leak screening; it does not require proof of implicit backend headers or all
backend traffic. HTTPOperation explicitly marks dynamic inputs and redirects.
Redirect capability alone does not prevent automatic approval of a complete clean
scan, including Claude WebFetch. Screening does not inspect subsequent redirect
destinations or response content and cannot detect every secret. Without Gitleaks
requests still use the human queue.

Recognize literal curl GET under supported wrappers and compositions: -s/-S/-f
and long forms, -X/--request GET, -H/--header literal headers, and one URL. Retain
all duplicate header values for scanning. -L/--location retains redirect capability
and permits screening of reported data. Header-file input is incomplete; other curl flags/effects require
review. Dynamic curl data never executes to discover its value. Curl config
must be absent in known HOME/CURL_HOME/XDG locations, or disabled by a first
-q/--disable. Config files can otherwise add uninspected uploads or redirects.
No candidate curl process is run.

Feed raw JSON, raw URL, headers/body and bounded URL/HTML/base64 decoded variants
through scanner stdin. Limit combined input to 128 KiB and decoding to three
levels. Discover scanner functionality through bounded local help queries:
prefer `gitleaks stdin`, otherwise use `gitleaks detect --pipe`. Require explicit
config, JSON report, redaction and findings-exit-code support. Use boolean
`--redact` with either CLI; pass optional suppression-disable/native-decode flags
only when advertised. Native decoding requires suppression-disable support;
bounded application decoding applies to both profiles.

Version formatting is not an eligibility gate. Record a recognizable version
when available, otherwise `unavailable`; never audit arbitrary version output.
Record gitleaks-default-v2-decode3-no-inline-allow and the selected stdin or
detect-pipe profile with the outcome. Use
application-owned configuration extending the scanner's built-in default rules,
independent of repository rules, .gitleaksignore, inline allows or inherited
GITLEAKS_* variables. Raw and decoded input containing `gitleaks:allow`
(case-insensitive) requires review with get.validation_incomplete before scanning. This
conservative restriction applies even to harmless occurrences: old scanners can
suppress findings based on this marker and have no disable flag. Never treat a
suppressed clean result as approval. Modern suppression-disable flags provide
additional protection when supported.

Request bytes never appear in scanner process arguments. A scanner executable
resolving inside the candidate project is rejected rather than executing repo code.

The scanner runs in a private temporary directory with isolated HOME/config,
redacted report flags, a three-second deadline, bounded stdout/report reads and
discarded stderr. Exit 0 requires a valid empty JSON array for approval. Exit
42/findings, mismatched exit/report semantics or invalid reports never approve.
Cancellation kills the process group and waits for the child; scratch files are
removed. The scanner is never installed automatically and no external scanning
service, destination allowlist or model risk gate is involved.

## Validation and replay

Tests cover required shell outcomes, executable/configuration facts, containment,
identical file decisions across builder, reviewer, architect, documenter, tester
and unspecified roles, GET missing/clean/finding/failure/malformed/timeout/incomplete
cases, encoded and
explicit inputs, actual fake-executable invocation, cancellation and Session
shutdown. Tests never execute candidate commands or send candidate HTTP traffic.

Private replay input stays outside the repository. 519 extracted requests were
available. Use reported Codex cwd; Claude Bash has no current cwd evidence, so
neither launch cwd nor an embedded cd is treated as complete backend evidence.
Participant roles are not approval inputs and require no replay assumptions.

| Requests | Approve | Decline | Review |
|---:|---:|---:|---:|
| 519 | 162 | 0 | 357 |

Reasons: file.project_contained 162; file.protected 3;
file.ignored_or_unknown 1; file.path_unvalidated 1; shell.cwd_unvalidated 197;
shell.startup_unvalidated 153; policy.evidence_incomplete 2. No scanner decision
was reached in this historical corpus: the literal GET occurs inside a login wrapper.

Sanitized representatives: Approve `Edit <project>/docs/<file>`;
Review `/bin/zsh -lc '<script>'`, `Bash '<script>' (cwd unknown)`, and
`Edit <project>/AGENTS.md`. There is no Decline representative.
These use the current historical project filesystem and local execution facts;
they do not establish historical filesystem state or successful execution.

The replay test accepts CODEROOM_APPROVAL_REPLAY and CODEROOM_APPROVAL_REPLAY_ROOT.
It prints only record numbers, outcomes and redacted reasons. Earlier role-based
replay analysis in the restart/review notes is superseded by these results.

Checks for the role-independent change passed: race-enabled approval, Session,
Claude and Codex tests; repository lint (zero issues); branding; and diff whitespace
validation. The public Session role table covers identical reads, writes and
protected/ignored/outside paths for all listed roles. No separate capability
enforcement, shell or Gitleaks behavior changed.

Earlier implementation checks: `go test ./...` and `make pre-commit` (branding,
goleak, lint and the full race suite) passed. An earlier full-race handoff timeout
passed five targeted reruns and the final full suite. Build passed. No live
backend integration tests were run.

The installed Ubuntu Gitleaks 8.16.0-1build2 was tested through the real evaluator
with fabricated input only. Its version output is a build placeholder; capability
detection selects detect-pipe and records version unavailable. An ordinary URL
approves; synthetic raw/base64 tokens require review as findings; raw, percent/base64
encoded and explicit header/body suppression markers require review as incomplete
validation. No HTTP is sent and the package does not need replacing. These
checks supersede the earlier version-gated smoke failure and are separate from
the 519 historical requests. Fake executables test both CLI profiles and failure
semantics without depending on an installed scanner.

Run only the local-scanner integration test with:
`go test -tags integration ./internal/approval -run '^TestInstalledGitleaksGET$' -v`.
It skips when Gitleaks is absent and never executes a candidate command or HTTP.
Compatibility validation passed: full unit suite, focused approval/Session race
tests, scanner-only integration tests with the race detector, regular and
integration-tag lint (zero issues), branding, goleak and diff whitespace checks.
A broader Session integration invocation was stopped and is not counted as
completed validation.

## Specific open work

### GET human review fallback (2026-12-06)

`TestApprovalPolicyGETRequiresHumanReview` verifies that synthetic findings on
both redirect-capable and nonredirecting input require review after one scan.
Both human accept and decline resolve through the existing FIFO. Clean
redirect-capable input bypasses manual review and accepts once. This supersedes
the earlier redirect-only review restriction; see [the handoff](get-redirect-screening-handoff.md).
The public finAPI URL is a test input, not evidence of a redirect or secret.
This supersedes earlier automatic-decline decisions for GET screening.

Session prepends a static screening warning while preserving original explanation,
evidence, options and diagnostic identity. Findings include a total count and at
most eight unique rule IDs (1–64 ASCII letters, digits, dot, underscore or hyphen,
starting with a letter or digit). Malformed IDs are omitted; raw secrets, matches,
descriptions, report JSON and subprocess errors are never copied into warnings.
Non-object report entries are scanner failures, never clean results. Missing
metadata still produces a generic possible-secret warning. Scanner-local timeout
requires review; owning cancellation withdraws without a new prompt.

Redirect-screening validation (2026-12-06): focused approval, Session and Claude
tests passed, including deterministic fake-scanner WebFetch allow and human
accept/decline responses. `make pre-commit` passed branding, goleak checks,
zero-issue lint and the full race suite after rerunning outside the sandbox for
Snap confinement. The separate installed-Gitleaks integration check passed
using fabricated data without HTTP. No integration-tagged tests changed and no
live model calls were made. `git diff --check` passed.

### Other coverage gaps

- Subsequent redirect destinations and implicit backend transport data remain
  outside reported-data screening. Interception could extend coverage but is
  not required for automatic GET/WebFetch approval after a complete clean scan.
- Login shells need inspectable/trusted startup behavior. Zsh installations
  with executable system startup configuration remain review-only; portable
  discovery of custom compile-time zshenv locations is not implemented.
- Filesystem, executable, environment and Git facts are checked before approval;
  the existing backend sandbox remains necessary against concurrent changes.
- Broader options, revision grammar, glob/escape expansion, loops, redirections,
  test/build execution and writes through shell commands are outside this subset.
  They remain human-reviewed, not silently treated as implemented.
- Scanner rules detect known patterns, not every possible secret. Scanner identity
  is recorded; bounded redacted rule summaries appear in manual evidence.
  Raw findings are never included in activity.

## POSIX sh launch increment (Codex/general)

Codex now filters inherited `BASH_ENV`/`ENV`, emits the three documented normal
launch overrides, and composes sh guidance at the thread handshake without
mutating participant instructions. Custom peers preserve argv and receive child
filtering only. Dependency tests cover missing and non-system shell rejection;
the local Linux `/bin/sh` resolves to `/usr/bin/dash`.

Deterministic adapter tests preserve the actual direct sh wrapper and reported
cwd, including unknown cwd. Existing Session tests cover authoritative cwd and
unchanged manual review; evaluator cases additionally cover contained direct-sh
reads, contained `cd`, redirections, substitutions, loops and startup assignments.
Parent startup variables remain review-only under existing policy. Neither
approval policy nor Session production code changes.

The system-prompt replay startup expectation was updated for composition; its
recorded model response remains historical. No new live model experiment was
run. Direct sh runtime selection, an actual sh automatic approval, explicit-login
rejection and supported-version configuration merging/profile precedence are
unverified. Unrelated environment keys are preserved structurally by leaf
argv overrides; effective backend precedence still needs runtime evidence.
macOS remains unverified. Claude implementation and validation are recorded
separately below and are not established by these Codex tests.

Validation for Bill's Codex/general change: focused Codex, approval and Session
unit tests passed. `make pre-commit` passed branding, goleak checks and lint
(zero issues), then failed in the unchanged Session test
`TestSession_sweepKeepaliveSkipsPreparingParticipant` at
`prepareParticipantForWork`; Codex and approval race suites passed. That Session
test subsequently passed 20 isolated race-enabled repetitions. The full
pre-commit run remains failed; the isolated rerun does not establish a clean
full suite. Initial sandbox attempts were blocked by Snap confinement; checks
were rerun outside the sandbox. `git diff --check` passed. No integration-tagged
tests changed, so integration lint was not required. No live probes were run.

Structural-review follow-up: Codex dependency verification and approval policy
now share the system-directory and file-permission metadata check in
`internal/shell.CheckSystemExecutable`; lookup behavior and dependency diagnostics stay with their
callers. Focused Codex, approval and Session tests passed. A fresh complete
`make pre-commit` passed, including zero-issue lint and the full race suite;
this supersedes the earlier failed run as the latest validation result without
claiming the intermittent Session test was fixed. `git diff --check` passed.
Runtime sh selection and configuration precedence remain unverified.

Dedicated Codex shell integration coverage was reduced after Ada's review to
one configuration test and one Session live positive-path test. The zero-turn
`TestIntegShConfiguration` checks supported conflicting base settings through
production argv/child filtering and `config/read`, using disposable configuration.
It asserts login disabled, empty startup entries and an unrelated sentinel
retained in the merged config. Unsupported profile keys were removed.

`TestIntegCodexShApproval` uses normal startup and existing Codex authentication.
Two prompts (`cat sample.txt`, `cd sub && ls`) leave shell/login selection to
startup guidance. Each requires actual direct-sh/cwd evidence, successful exit,
and a matching real callback accepted once by Session without human review.
Execution without a callback fails coverage. Formatted audit checks, raw accept
counting, rollout parsing, the API-key requirement and synthetic harness are gone.
Explicit-login rejection diagnostics and runtime environment checks are deferred.

The proposed Linux-only scope is repository pin 0.163.0, `gpt-6.1-sol` at low
effort, two turns without retries, three minutes overall and 90-second waits.
The configuration-only peer has a 60-second deadline and process-group cleanup;
the live test uses existing Session cleanup. Scoped commands and opt-in gates
are documented in `agent-shell-sh.md`. Neither real-backend test has run;
configuration precedence, direct-sh runtime behavior and macOS remain unverified.
No production policy/Session code, account settings or staging were changed by
this revision. The executable-helper consolidation into `internal/shell` is now implemented.

Validation after reduction: focused Codex/approval/Session unit tests passed;
compile-only integration checks passed; `make test-integration-lint` reported
zero issues; staged and unstaged whitespace checks passed. The two test files
now total 378 lines, replacing the six-file harness. No real-backend test or
live model call was run, so runtime claims remain pending validation.

Executable-helper consolidation validation passed: focused shell/Codex/approval/
Session tests, full `make pre-commit` (including race tests), integration lint
(zero issues), and staged/unstaged whitespace checks. Direct metadata tests use
only temporary files and a private pure predicate; no system fixtures, candidate
execution or live backend calls were introduced. Shell runner behavior is unchanged.

### Codex scoped validation completion, 2026-12-04

The earlier pending-runtime statements above are superseded for the scoped Linux
checks. Ada ran the zero-model `TestIntegShConfiguration` successfully against
0.163.0: merged settings disabled login shells, cleared both startup variables
and retained the unrelated sentinel despite conflicting base settings.

The human subsequently ran `TestIntegCodexShApproval` and supplied passing output
(16.66 seconds), reporting Linux/amd64, backend 0.163.0 on Ubuntu 26.4.0,
`gpt-6.1-sol`, low effort and resolved sh `/usr/bin/dash`. Reviewed assertions
require both ordinary prompts (`cat sample.txt`, `cd sub && ls`) to produce direct
system-sh non-login wrappers, fixture cwd, exit zero and matching real callbacks
accepted once by Session with no human review. The log does not print the exact
accepted wrapper variant. This completes the bounded positive-path validation;
it does not establish universal guidance adherence, explicit-login rejection,
runtime environment or macOS behavior. No further live call was made for review.
Commands and detailed limits are in `agent-shell-sh.md`.

## Claude shell guidance and environment increment

Claude now filters inherited `BASH_ENV`/`ENV`, merges empty startup variables
into session-local settings and appends POSIX syntax guidance. The existing
Bash cwd hook and custom-command argv are preserved. Direct sh enforcement is
outside the Claude scope; approval policy and Session behavior are unchanged.

Verified on Linux with Claude Code **2.1.334**, model **haiku**, using two live
model turns total:

- `TestClientLiveShellStartupEnv` passed. Output `[||kept]` showed empty
  `BASH_ENV`/`ENV` and preservation of an unrelated project environment variable.
- `TestClientLiveBashCwd` passed. Approvals retained the cwd supplied by the
  existing hook. This separate test supplies the cwd evidence; the environment
  result does not establish automatic approval for its `printf`.

The environment test now requires exact trimmed output `[||kept]` and exit
status 0. Ada reviewed the tightened assertion but did not rerun live calls.
Focused tests, integration compilation, lint and whitespace checks passed in
final review; no further production changes were required.

The design originally named **2.1.325**, which was not tested. Managed-settings
precedence and macOS remain unverified. POSIX-guidance adherence also remains
unverified because the live test supplied the exact command. The observed
environment result is bounded evidence, not an unconditional environment
guarantee or a change to automatic-approval eligibility.
