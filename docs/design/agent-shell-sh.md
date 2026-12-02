# Design: non-login POSIX sh for agent commands

Status: design for later implementation, 2026-11-22. The only new shell target
is `/bin/sh`. This document supersedes the Bash preference and multi-shell
proposals in [the earlier research](codex-shell-startup.md). No production code,
new prototype or live model experiment is part of this design task.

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
| Codex `process.go` | Inherits environment; builds `-c` overrides; custom command bypasses generated arguments | Apply launch controls at this boundary |
| Codex `rpc_io.go` | Sends supplied system prompt as thread `developerInstructions` | Compose guidance here before the handshake |
| Claude `process.go` | Builds a child environment and `--append-system-prompt`; supports custom command | Extend existing environment filtering and argument composition |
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

Extend `childEnv` to remove inherited BASH_ENV and ENV while preserving current
nested-session filtering and background-task controls. On the normal Claude CLI
path, supply session-local settings JSON with `env.BASH_ENV` and `env.ENV` empty,
through `--settings`; preserve all unrelated settings and hooks. Its documented
[settings precedence](https://code.claude.com/docs/en/settings) gives managed
settings higher priority, so no unconditional environment guarantee is claimed.
Validate this behavior on 2.1.325; do not infer it solely from current docs.

Append this fixed suffix to the existing participant system prompt:

> Write shell commands using POSIX sh syntax. Avoid shell-specific syntax and
> startup configuration. Use the native command tool; do not add an inner shell
> solely to implement this instruction.

Do not set `CLAUDE_CODE_SHELL=/bin/sh`, add a shell prefix, or alter the cwd hook.
Claude's effective outer-shell startup remains outside the guarantee of this
increment. Existing approvals must not be upgraded on the strength of this
instruction or the cleaned launch environment.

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
