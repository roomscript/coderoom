# Design: non-login POSIX sh for agent commands

Status: adapter launch controls and guidance implemented; scoped Linux Codex
configuration and live approval validation complete, 2026-12-04. Claude Linux
validation is recorded below.
The only new shell target
is `/bin/sh`. This document supersedes the Bash preference and multi-shell
proposals in [the earlier research](codex-shell-startup.md).

## Resume checkpoint

Current state, 2026-12-04:

- Both adapters' launch changes and the shared executable check in
  `internal/shell` are implemented and reviewed. Claude environment merging and
  Bash cwd were verified on Linux, Claude Code 2.1.334, haiku. Detailed evidence
  and limitations are in `approval-policy-test-cases.md` and
  `pkg-agent-claude.md`. Do not repeat implementation from the historical steps
  and review notes below.
- Scoped Codex validation is complete on Linux. The zero-model
  `TestIntegShConfiguration` passed against backend 0.163.0. The human ran
  `TestIntegCodexShApproval` successfully (16.66 seconds), with backend 0.163.0,
  `gpt-6.1-sol`, low effort and `/bin/sh` resolving to `/usr/bin/dash`.
  Both ordinary read prompts satisfied direct-sh, cwd, exit-status and real
  Session automatic-approval assertions. Evidence and limits appear under
  “Reduced integration coverage after review.” No additional live run is needed
  for this scoped validation.
- `CODEX_VERSION` remains 0.163.0. Both scoped tests require
  `CODEX_VERSION_OVERRIDE` to match that pin. A new Codex assistant session or
  newer installed CLI does not change the repository pin or establish backend
  compatibility. Normal adapter launch uses unversioned `@openai/codex` unless
  the override is supplied. Record the actual backend version; agree a separate
  upgrade/comparison scope before changing the pin or the validation target.
- Claude managed-settings behavior, macOS and spontaneous POSIX-guidance
  adherence remain unverified follow-ups. Direct sh enforcement for Claude is
  outside scope. Codex explicit-login rejection and runtime environment
  inspection are deferred; the configuration test proves merged settings only.
- Ada remains architect/reviewer; Bill owns Codex/general work and shared notes;
  Ed owns Claude. Leave staging and commits to the human. Read the repo's
  `AGENTS.md` and `docs/code-review.md` before continuing.

## Problem, scope and acceptance criteria

Codex normally wraps commands in the account's login shell. The evaluator cannot
auto-approve those requests when startup behavior is unvalidated, even when the
command itself belongs to the supported read subset. Prefer portable POSIX
commands and direct, non-interactive, non-login `/bin/sh` where the backend can
select it. Profile-dependent tools are not required for this setup. The human
accepts model selection of another shell; this is a preference, not a shell-only
execution boundary.

Acceptance criteria:

1. Normal Codex launch enforces `allow_login_shell=false`; startup instructions
   request `shell: "/bin/sh"`, `login: false` for shell calls. A live approval
   must show the actual direct sh wrapper and authoritative cwd before claiming
   the sh path works. The previous live experiment established a different
   shell, not sh.
2. Both adapters ask for POSIX-compatible command syntax. Claude retains its
   native tool; see the explicit backend limitation below. No instruction
   requires an inner `sh -c` just to satisfy a label.
3. Child launch environments omit inherited `BASH_ENV` and `ENV`; ordinary
   backend settings must not restore nonempty values. No parent environment,
   account shell, global config, HOME, PATH or startup file is changed.
4. Existing policy remains authoritative. Supported sh reads may auto-approve;
   unknown cwd, unsupported syntax and other existing review cases retain their
   decisions. No command rewriting, parser expansion or environment-check
   relaxation is included.
5. Participant instructions are preserved, composed once with backend guidance
   before startup. Empty participant instructions still receive shell guidance.
6. No new preference UI, configuration framework, queue, decision cache or
   approval-contract fields. Existing supported shell forms are not removed;
   they simply are not targets of this increment.

## Observed boundaries

| Component | Current behavior | Consequence |
| --- | --- | --- |
| Codex `process.go` | Filters inherited startup variables and builds launch `-c` overrides; custom command bypasses generated arguments | Custom peers receive child filtering only |
| Codex `rpc_io.go` | Composes guidance with supplied system prompt as thread `developerInstructions` | Preserves participant instructions |
| Claude `process.go` | Filters inherited startup variables, merges session settings and composes `--append-system-prompt`; supports custom command | Custom commands retain argv and receive child filtering only |
| Claude approvals | Bash-tool input command plus cwd from the per-call hook | Preserve this evidence; it does not identify a direct sh outer shell |
| `approval/shell.go` | Accepts literal `sh -c` wrappers; checks executable, parent environment, cwd and body | No new parser or sh-specific policy mode needed |
| Session | Evaluates once, maps automatic choices, queues human review | No ownership or state change needed |

Codex 0.163.0 has a per-call shell selector, but selects an installed executable
by shell type; it does not promise to execute the literal supplied path. Setting
SHELL does not override its account-shell discovery. Record the actual wrapper
rather than assuming it is `/bin/sh`. An allowed system path such as `/usr/bin/sh`
is acceptable if the existing executable check passes.

The [Claude environment reference](https://code.claude.com/docs/en/env-vars)
explicitly limits `CLAUDE_CODE_SHELL` to working bash/zsh paths. `/bin/sh` is not
a supported direct override. Our adapter also strips inherited `CLAUDE_CODE_*`
variables. Therefore this increment gives Claude POSIX syntax guidance and child
environment cleanup, but makes no claim to enforce non-login sh in Claude.
This is an existing backend limitation, not a proposed second shell target.
If direct sh is required for Claude too, that portion is blocked on supported
backend launch control and needs a separate design decision; do not add wrappers,
MCP servers, aliases or private CLI patches to work around it in this increment.

`/bin/sh` is an interface backed by different implementations. Check presence
and system-executable eligibility at Codex dependency verification, not registry
construction (constructors must have no I/O). Record its resolved implementation
in test evidence. Initial live validation should cover the actual Linux host
and macOS before claiming both platforms. Unknown implementation behavior must
not be declared safe solely because its filename is sh.

## Launch and instruction design

### Codex

In `codexArgs`, add the process-local override `allow_login_shell=false`.
Set only the two startup variables to empty in the effective tool environment
using the existing `-c` configuration path:

```json
["-c", "allow_login_shell=false",
 "-c", "shell_environment_policy.set.BASH_ENV=\"\"",
 "-c", "shell_environment_policy.set.ENV=\"\""]
```

These are argv elements, not shell strings to concatenate. Pass each
override as its own argument and verify TOML parsing, map merging and profile
precedence against the supported CLI. Preserve unrelated user environment
settings. Removing inherited variables from `cmd.Env` is separate from these
tool-environment overrides. Do not set SHELL as a substitute for shell selection.

Compose participant instructions with a fixed Codex suffix:

> Write shell commands using POSIX sh syntax. Select /bin/sh as the shell and
> set login to false for shell calls. Avoid shell-specific syntax and startup
> configuration. If this shell is unavailable, report that rather than silently
> relying on login profiles.

This remains model guidance. If it chooses another shell, preserve and evaluate
that request normally. Do not silently retry it under sh or alter backend bytes.

### Claude

`childEnv` removes inherited BASH_ENV and ENV while preserving current
nested-session filtering and background-task controls. On the normal Claude CLI
path, the adapter supplies session-local settings JSON with `env.BASH_ENV` and
`env.ENV` empty through `--settings`, preserving unrelated settings and hooks. Its documented
[settings precedence](https://code.claude.com/docs/en/settings) gives managed
settings higher priority, so no unconditional environment guarantee is claimed.
The design originally targeted 2.1.325, which was not tested. Linux live
validation used 2.1.334; managed-settings precedence remains unverified.

The adapter appends this fixed suffix to the existing participant system prompt:

> Write shell commands using POSIX sh syntax. Avoid shell-specific syntax and
> startup configuration. Use the native command tool; do not add an inner shell
> solely to implement this instruction.

Do not set `CLAUDE_CODE_SHELL=/bin/sh`, add a shell prefix, or alter the cwd hook.
Claude's effective outer-shell startup remains outside the guarantee of this
increment. Existing approvals must not be upgraded on the strength of this
instruction or the cleaned launch environment.

### Claude validation results

Verified on Linux with Claude Code **2.1.334**, model **haiku**, using two live
model turns total. `TestClientLiveShellStartupEnv` passed: output `[||kept]`
showed empty `BASH_ENV`/`ENV` and preservation of an unrelated project environment
variable. `TestClientLiveBashCwd` passed separately, showing that approvals
retained the cwd supplied by the existing hook. The environment result does not
establish automatic approval for its `printf`; cwd evidence comes from the
separate cwd test.

The environment assertion now requires exact trimmed output `[||kept]` and exit
status 0. Ada reviewed that tightening without rerunning live calls. Final
review passed focused tests, integration compilation, lint and whitespace
checks. No further production changes were required.

Managed-settings precedence, macOS and POSIX-guidance adherence remain
unverified; the live environment test supplied the exact command. Direct sh
enforcement remains outside the Claude scope. These results do not validate
2.1.325 or establish an unconditional tool-environment guarantee.

### Shared implementation boundary

Keep guidance composition in the adapters' existing startup-prompt path so
registry clients and recorder clients behave consistently. Preserve the supplied
prompt field unchanged; derive the composed prompt when building arguments or
handshake parameters, avoiding duplicate suffixes on restart. Two short
backend-specific suffixes need no prompt-policy subsystem.

Environment builders take the parent slice and return a fresh slice. No global
`os.Setenv`, shared mutable configuration or logs of inherited values. Custom
command overrides retain their exact argv and receive child filtering, but no
Codex or Claude CLI flags. They are test/replay seams, not verified production
configuration routes. Document that their caller owns tool-environment behavior.

## Policy and lifecycle ownership

Backend configuration is fixed at participant startup; changes require a new
participant process. Each backend still chooses, starts and cleans up its tool
processes. Adapters own protocol I/O, actual command evidence and per-call cwd.
Codex supplies reported cwd; Claude's reader relays hook cwd by tool-use ID and
clears it under the existing turn lifecycle. No launch cwd is substituted.

Policy still checks coderoom's parent environment. Child cleanup does not make
that check attest the child's environment; preserve conservative review when
the parent has startup variables or imported functions. Arbitrary backend
environment changes and execution/evaluation races remain limitations of the
current contract. Do not add a trusted-environment boolean or infer one from sh
instructions. Managed settings and Claude settings reloads also prevent treating
startup sanitization as a lifetime attestation.

For each request, Session owns evaluation and maps Approve/Decline or admits
Review to the existing FIFO. The approval hub owns choice-versus-cancellation
arbitration and settlement; observers run outside its locks. Backend failure,
turn cancellation and shutdown keep their current withdrawal/cleanup behavior.
A settled decision does not prove execution, and cancellation does not prove
that already-running tools stopped. No new work, goroutines, temporary files,
locks or cleanup owners are introduced.

## Implementation sequence and verification

### Ownership and handoff

Agreed implementation split, 2026-12-02:

- **Bill: general requirements and Codex.** Own the Codex launch controls,
  environment filtering, prompt composition, dependency checks and corresponding
  tests. Verify the unchanged policy boundary through existing approval/Session
  seams. Update `pkg-agent-codex.md` and the Codex/general validation notes in
  `approval-policy-test-cases.md`; coordinate final repository checks after both
  backend changes are present.
- **Ed: Claude.** Own Claude child-environment filtering, session-local settings
  merging, POSIX prompt guidance and corresponding tests. Preserve the Bash cwd
  hook and custom-command argv. Update `pkg-agent-claude.md`; supply Claude
  validation results and limitations to Bill for the shared validation notes.
  Direct sh enforcement is outside this assignment.
- **Ada: architecture and final review.** Review the combined diff against the
  acceptance criteria and lifecycle boundaries in this document.

General requirements do not imply a new shared environment or prompt subsystem.
Each adapter owns its small backend-specific implementation. Bill and Ed can
work independently in their adapter directories and package design documents;
Bill owns edits to the shared approval-policy validation notes. Leave evaluator
and Session production code unchanged. Report a newly discovered contract gap
before changing these boundaries.

This handoff authorizes production implementation and deterministic validation.
It does not set a live-probe budget: agree the backend versions, model-turn cap,
commands and platform scope before new live experiments. Until then, explicitly
report direct sh runtime behavior and settings precedence as unverified where
they lack evidence. Do not equate unit-test success with live acceptance.

### Code map and execution steps

Concrete code and test locations for the implementation handoff:

- `internal/agent/codex/process.go`: filter the child environment and add the
  three normal-launch configuration overrides. `rpc_io.go`: derive the composed
  developer instructions without mutating `process.systemPrompt`.
- `internal/agent/codex/dependencies.go`: add the sh executable check only for
  normal launches; preserve custom-peer dependency behavior. Extend
  `dependencies_test.go` and the launch/handshake tests in `client_test.go`.
- `internal/agent/claude/process.go`: extend `childEnv`, supply session settings,
  and compose the prompt in `claudeArgs`. Extend the existing argument and
  environment tests in `client_test.go`; preserve the initialize hook tests.
- Keep `internal/approval` and Session production behavior unchanged. Use their
  existing test seams to verify actual command evidence and decision outcomes.
- Update `pkg-agent-codex.md`, `pkg-agent-claude.md` and the approval-policy
  validation notes after implementation. Record live evidence separately from
  deterministic tests; untested platforms remain explicitly unverified.

1. Add environment filtering and prompt composition with focused adapter tests.
   Cover duplicate environment entries, empty values, parent-slice preservation,
   nested Claude variables, unchanged user prompts and exactly one suffix across
   restarts. Keep custom-command argv exact. Verify `/bin/sh` through existing
   dependency checks with deterministic missing/non-system executable cases.
2. Add normal-launch configuration and precedence tests. Confirm Codex rejects
   explicit login requests and preserves unrelated environment settings; confirm
   Claude settings merging and hook registration survive. If supported-version
   precedence cannot be established, report that limitation before claiming tool
   environment cleanup; do not relax policy to compensate.
3. Reuse existing adapter/Session test seams for actual sh-wrapper requests with
   authoritative cwd: contained read and `cd sub && ls` approve; unknown cwd,
   login wrappers, redirections, substitutions, loops and startup environment
   controls retain review. Other-shell fallback remains governed by current
   policy, not a blanket rejection. Preserve full evidence and response choices.
4. Verify direct sh selection and a real automatic approval on Codex, with
   backend version and resolved sh implementation recorded. For Claude verify
   POSIX-compatible command bodies, cwd and environment merging, explicitly
   distinguishing these from direct sh launch. Commands executed without an
   approval callback are not auto-approval evidence. Prior experiments are not
   sh validation. New live probes/prototypes require an agreed bounded scope.
5. Run focused tests, `make pre-commit`, `make test-integration-lint` when tagged
   tests change, and `git diff --check`. Run live tests separately with explicit
   scope. Update adapter docs and approval-policy validation notes with observed
   results, then measure fresh approval reasons rather than reusing historical
   missing-cwd counts. Leave staging and commits to the human.

No general environment contract migration is included. If future evidence
requires relaxing parent-environment checks, design that contract separately
with actual backend consumers and cancellation/restart ownership specified.
Existing Bash/zsh research is historical evidence only; there is no planned
second-shell implementation or multi-shell rollout in this design.

## Proposed integration coverage

The existing shared-session transcript smoke test explicitly excludes
scenario-specific startup configuration. Add dedicated integration-tagged
coverage instead of relying on that sweep or unit argv assertions:

- **Configuration contract, without model turns where possible.** Start the
  real pinned app-server using the normal production launch-argument builder.
  Use disposable configuration with conflicting supported base startup settings
  and an unrelated sentinel environment key. Inspect effective settings through
  the pinned protocol's `config/read` surface, subject to confirming its returned
  scope. Assert login disabled, empty startup variables and retained sentinel.
  Never edit account configuration or copy credentials into fixture output.
  Reading effective configuration alone does not establish tool execution.
- **Bounded live execution contract.** In a disposable project, request a
  contained read and `cd sub && ls`, capture the actual direct sh wrapper and
  reported cwd, and require at least one real approval callback evaluated by
  Session to Approve/accept once. A missing callback is missing coverage, not a
  passing automatic-approval test. Include an ordinary read prompt that leaves
  shell/login selection to startup guidance. Explicit-login rejection diagnostics
  and runtime environment investigation are deferred to a separately bounded
  investigation. Do not log inherited environment values.

The live test must use the normal launch path; a custom app-server argv bypasses
the controls under test. Record backend/model version and resolved sh
implementation. Bound turns and time; do not retry indefinitely to obtain model
compliance. Model failure to select sh must be reported separately from adapter
or policy failure: one successful run establishes the path, not reliable
adherence across tasks. Linux and macOS results remain separate evidence.

This is proposed coverage, not completed validation or authorization to run live
models. Agree a concrete turn budget and platform scope before implementing a
new playground probe or running the live test.

### Architecture review of the proposed integration harness

Review, 2026-12-02: request simplification before accepting the dedicated tests
as permanent coverage. The six integration files total 935 lines. Bounds,
disposable configuration and real approval evidence are appropriate; their
current combination introduces a test subprocess protocol, rollout-file reader,
wrapper decoder and overlapping decision observations for a small increment.

Recommended revision:

- Keep the zero-turn configuration test with an isolated backend environment and
  conflicting supported base settings. Remove unsupported profile startup keys;
  document that the pinned profile type cannot override them rather than
  treating ignored keys as a useful precedence scenario.
- Keep a small live positive-path check through normal Codex/Session startup.
  Establish the real wrapper/cwd, Session acceptance and absence of human review.
  Reuse existing lifecycle/test facilities where practical. Do not separately
  count formatted audit messages and raw accept responses when the Session
  callback already supplies the authoritative decision.
- Include an ordinary read prompt that relies on startup shell guidance. The
  present prompts explicitly supply shell and login on every turn, so they
  establish explicit selection support but do not exercise guidance-driven
  selection. Describe model compliance as bounded observational evidence.
- Do not require a new API-key authentication route without an explicit user
  decision. The current isolated live CODEX_HOME creates this requirement; the
  existing integration tests use existing Codex authentication. Separate the
  isolated config fixture from live authentication needs.
- Defer the rollout-based explicit-login diagnostic and detailed input
  classification to separately agreed investigation if protocol evidence cannot
  establish them cheaply. A dependency on the backend's private rollout schema
  and rejection text needs a stronger justification than these two integration
  contracts alone. Keep any necessary process cleanup and finite deadlines.

Synthetic evidence tests and staged/unstaged whitespace checks passed during
review. Neither real-backend test was run. This review does not authorize a live
experiment or change production behavior.

### Reduced integration coverage after review

Architect validation, 2026-12-02: the scoped zero-model command below passed
(`TestIntegShConfiguration`, 2.13 seconds). Initialize reported
`coderoom-sh-config/0.163.0 (Ubuntu 26.4.0; x86_64)` (followed by terminal/client
metadata). The returned merged config explicitly disabled login shells, retained
empty entries for both startup variables, and preserved the unrelated synthetic
sentinel despite conflicting base configuration. Go initially failed inside the
sandbox with a Snap confinement error; the same scoped command succeeded outside
the sandbox. No model turn was submitted. This establishes merged base-setting
precedence only. The subsequent live result below establishes direct-sh selection
and automatic approval; runtime environment, explicit-login rejection and macOS
remain unverified.

Human-run live validation, reported 2026-12-04: the exact scoped live command
below passed (`TestIntegCodexShApproval`, 16.66 seconds; package 16.672 seconds).
Output reported Linux/amd64, backend `coderoom/0.163.0` on Ubuntu 26.4.0,
effective model `gpt-6.1-sol`, effort `low`, and resolved sh `/usr/bin/dash`.
Review of the test assertions confirms that both `cat sample.txt` and
`cd sub && ls` produced an accepted direct `/bin/sh` or `/usr/bin/sh` non-login
wrapper, authoritative fixture cwd, exit status zero and a matching real approval
callback accepted once by Session without human review. The output does not
print which accepted sh path or quoting variant was used. This is bounded
guidance-adherence evidence for two turns, not a general compliance guarantee.
No additional model calls were made for this review.

The permanent coverage is now two integration-tagged tests:

- `internal/agent/codex/integ_shell_config_test.go`: `TestIntegShConfiguration`
  starts the real app-server with production `codexArgs` and `childEnv`, using
  a disposable child `CODEX_HOME`. Only `initialize` and `config/read` are sent;
  no login or model turn is needed. Supported base settings deliberately conflict
  with the launch overrides. Assertions require explicit login false, empty
  `BASH_ENV`/`ENV` entries, and preservation of an unrelated synthetic setting.
  This checks the returned merged config, not effective tool execution. Legacy
  profile startup keys are unsupported by the pinned type and are omitted.
- `internal/session/integ_codex_shell_test.go`: `TestIntegCodexShApproval` uses
  normal `codex.New` startup and the current Codex login, with a temporary
  project. Two ordinary command prompts request `cat sample.txt` and
  `cd sub && ls`, without specifying shell or login. They request escalation
  solely to obtain a real callback, without a prefix rule. Each must produce a
  direct system-sh wrapper, authoritative fixture cwd, successful command exit,
  and a matching callback accepted once by Session with no human review.
  Missing callbacks fail coverage. Existing Session lifecycle helpers are reused.

The subprocess fixture protocol, API-key requirement, unsupported profile keys,
rollout reader, synthetic harness, wrapper decoder, formatted-audit assertions,
raw-response counting and detailed model-input classification were removed.
No production code or test-only production export is needed. Explicit-login
rejection diagnostics and runtime environment inspection remain deferred. The
executable-helper consolidation described in `pkg-shell.md` is now implemented.

Both tests require `CODEX_VERSION_OVERRIDE` to equal the repository pin and
have independent opt-in gates. Neither mutates the test process environment or
writes account configuration/credentials/startup files. The configuration peer
has a 60-second deadline and process-group cleanup. The live test uses existing
Session shutdown, a three-minute context, 90-second startup/turn waits, at most
two submitted turns and no retries. Model reasoning within a turn is bounded
by the deadline. Selected backend/model and OS/resolved-sh metadata are logged.
A selection mismatch is reported as guidance/selection evidence, not attributed
to the model or backend without further investigation. A passing run establishes
only bounded observational evidence of guidance adherence.

The human completed the proposed first live scope: Linux only, repository
pin 0.163.0, model `gpt-6.1-sol`, low effort, the two commands above and the stated
deadlines. macOS requires separate evidence. Scoped commands used were:

```sh
# Zero model turns; disposable configuration only.
CODEX_VERSION_OVERRIDE=0.163.0 CODEROOM_SH_CONFIG_INTEGRATION=1 go test -tags integration ./internal/agent/codex -run '^TestIntegShConfiguration$' -count=1 -v -timeout=90s
# Two model turns maximum; existing Codex authentication.
CODEX_VERSION_OVERRIDE=0.163.0 CODEROOM_SH_LIVE_INTEGRATION=1 go test -tags integration ./internal/session -run '^TestIntegCodexShApproval$' -count=1 -v -timeout=4m
```
