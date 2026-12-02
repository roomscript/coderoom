# Research: Codex shell startup and approval coverage

Historical research. All implementation recommendations in this document are
superseded by [the sh-only design](agent-shell-sh.md). The earlier experiment
and source findings remain evidence; no Bash/zsh expansion is planned.

Status: source research and agreed six-turn experiment complete, 2026-11-22.
No production changes. Results: [playground findings](../playground/poc-codex-shell-startup.md).

## Problem and acceptance criteria

Claude per-call cwd is implemented. Historical Codex requests still illustrate
a separate obstacle: `/bin/zsh -lc '<body>'` reaches policy with cwd, but its
startup behavior is outside the validated shell subset. The historical replay
reported 153 startup-validation reviews; that is not a current savings estimate.

The desired result is a real Codex approval carrying a supported wrapper and
authoritative cwd, evaluated through adapter and Session. Ordinary supported
reads should approve; unsupported syntax, writes and unknown startup behavior
must retain human review. Never strip wrapper flags or substitute the body for
the actual backend command. Preserve the user's global configuration.

## Evidence and version boundary

Repository sources inspected: `internal/agent/codex/process.go`, `rpc_io.go`,
`rpc_types.go`, `rpc_approvals.go`; `internal/approval/shell.go`, `shell_test.go`;
the recorded `0.163.0/command-streaming` and `approvals-command-execution`
transcripts; architecture, concept and code-review docs.

`CODEX_VERSION` is 0.163.0, matching recorded fixtures. The installed CLI reports
0.171.0. Production `codexPackage()` uses unversioned `@openai/codex` unless
`CODEX_VERSION_OVERRIDE` is supplied. Therefore fixture, installed and launched
versions must be recorded separately in any experiment; this research does not
establish runtime parity between them.

Pinned upstream source establishes:

- [`allow_login_shell`](https://github.com/openai/codex/blob/rust-v0.163.0/codex-rs/config/src/config_toml.rs)
  defaults to true. False makes omitted `login` non-login and rejects explicit
  `login=true`. This is an enforced setting, not a model instruction.
- [`get_command`](https://github.com/openai/codex/blob/rust-v0.163.0/codex-rs/core/src/tools/handlers/unified_exec.rs)
  accepts a model-selected shell and otherwise uses the session shell.
- [`derive_exec_args`](https://github.com/openai/codex/blob/rust-v0.163.0/codex-rs/core/src/shell.rs)
  emits `-c` rather than `-lc` for non-login sh/bash/zsh. It does not add zsh `-f`
  or Bash `--noprofile --norc`.
- [`shell_detect`](https://github.com/openai/codex/blob/rust-v0.163.0/codex-rs/shell-command/src/shell_detect.rs)
  discovers the Unix account shell through passwd, then installed fallbacks.
  Setting `SHELL=/bin/bash` is not a reliable override. A model-provided shell
  path selects a shell type; Codex then discovers its executable.
- The pinned configuration types inspected expose no general default shell
  executable override. This is a bounded source finding, not a claim about all
  future versions or remote environment configurations.
- [Unified-exec snapshot selection](https://github.com/openai/codex/blob/rust-v0.163.0/codex-rs/core/src/unified_exec/shell_snapshot.rs)
  requires a POSIX login invocation; non-login requests do not use that snapshot
  path. Snapshot prewarming also skips environments with login shells disabled.
  Other execution paths still need live verification.

The current [configuration reference](https://developers.openai.com/codex/config-reference)
also documents `allow_login_shell`. Version-specific conclusions above use the
0.163.0 source rather than assuming current documentation describes the pin.

## What this means for coderoom

| Actual backend wrapper | Current evaluator |
| --- | --- |
| `bash -c '<body>'` or `sh -c '<body>'` | Can approve if body, cwd, executable and environment pass |
| `zsh -c '<body>'` | Review: unsupported wrapper, possibly startup validation first |
| `zsh -f -c '<body>'` | Can approve only with absent/comment-only known system zshenv files and supported body |
| Any login wrapper | Review |

Disabling login alone can help Bash-account machines. It does not close the
recorded zsh workflow. A per-call `shell: "/bin/bash", login: false` can produce
an already supported form, but asking the model to select it is best effort.
Policy must continue to evaluate what Codex actually reports.

coderoom currently inherits the app-server environment and adds no shell startup
override. Its launch arguments already use `-c` for other configuration; adding
`-c allow_login_shell=false` would fit that boundary. The upstream thread/start
schema also has a generic config map, but our DTO does not expose it. Prefer
the existing launch boundary for a process-wide setting rather than adding a
second configuration path solely for this use case. The custom app-server
command path bypasses normal argument construction and needs explicit treatment.

## Alternatives and recommendation

1. **Research non-login Bash through the real backend first.** Use the enforced
   non-login setting plus explicit Bash requests in an isolated experiment.
   This exercises existing evaluator behavior without expanding trust rules.
   It changes environment initialization: profile-defined PATH entries,
   functions and toolchain setup may disappear. It is not yet a recommendation
   to impose a new application default.
2. **Validate zsh startup.** Retains the account shell but requires inspecting
   user and system startup files, ZDOTDIR, conditional sourcing and compile-time
   locations. Accepting arbitrary startup scripts is not a small parser change.
   Defer until the simpler backend path has been measured.
3. **Prompt-only `login:false` and Bash guidance.** Useful for comparison, but
   provides no enforced default and is less reliable than option 1. Unexpected
   wrappers still receive review.

Recommend option 1 as the next evidence-gathering step. Do not change account
shells, user config, HOME, startup files, evaluator wrapper rules or approval
evidence to make the experiment pass. A product default or opt-in setting
requires a subsequent decision about preserving personal shell initialization.

## Agreed bounded experiment and implementation gate

The human agreed to this scope on 2026-11-22: extend the stdio playground approach,
with changes only under `playground/` and findings under `docs/playground/`.
Use a disposable project, the existing authentication, and at most six short
model turns on 0.163.0 initially; repeat on 0.171.0 only if needed and agreed.
Do not read or publish private startup contents or inherited environment values.

Compare default launch with `allow_login_shell=false`. Ask for an explicit
non-login Bash command, a command with shell/login omitted, and explicit
`login=true` under the disabled setting. Use `ls`, a contained file read and
`cd sub && ls` as supported bodies. Observe exact emitted wrapper/cwd and
whether configuration is accepted. Confirm the model's shell choice is actually
available in this app-server/model combination. Use a prompt-demanding policy
where supported, and distinguish execution events from actual approval requests;
a read that Codex runs without asking is not evidence of coderoom auto-approval.

Feed captured approval evidence into existing adapter/Session test seams with
controlled project/environment facts. Negative cases must retain review for
login/zsh wrappers, startup variables, shell writes and unsupported syntax.
Record model, backend version, effective settings, request reachability,
redacted policy reasons and any loss of tool availability. No network probes,
candidate HTTP, private replay or broad integration suite are needed.

If successful, implementation would affect launch argument construction and its
tests, optionally the existing startup instructions if best-effort Bash guidance
is chosen, backend-path acceptance coverage and relevant design docs. Choose
default versus opt-in before implementation; avoid a generic configuration
framework for one setting. Keep the policy grammar unchanged in this increment.

## Ownership and lifecycle

Codex owns shell selection and execution. The adapter preserves actual command
and cwd; policy owns evaluation; Session owns decision mapping, FIFO admission,
settlement and cancellation. Launch configuration is immutable for the process
lifetime and takes effect on the next participant launch. No new queue, shared
state, callbacks or locks are proposed. Existing failure, cancellation and
shutdown ownership remains, including work already running in the backend;
disabling login does not stop in-flight work or confirm an interrupt.

## Experiment outcome and recommendation

The six-turn run on 0.163.0 confirmed enforced non-login mode, unchanged default
zsh selection, and three automatic `shell.supported` approvals through the real
Codex adapter and Session for explicit Bash requests. Explicit `login:false`
also worked with the existing launch default. Thus launch changes are not a
prerequisite for reaching the evaluator. Default-wrapper `ls` ran without a
backend approval request and must not be counted as coderoom auto-approval.

The subsequent human decision below supersedes the initial recommendation to
retain production defaults. Broader reliability and ordinary prompt-volume
benefits remain unmeasured. See the findings for the complete matrix and
limitations. No evaluator expansion is justified by this run.

## Verification performed

Read local implementation/tests/fixtures and upstream pinned sources; checked
installed version (0.171.0); ran the agreed six-turn 0.163.0 playground probe,
fixed local policy controls and focused existing evaluator/Session/adapter tests.
The probe was built and run outside the sandbox after Snap confinement blocked
normal startup. No production edits or version-pin changes. `git diff --check`
passed. Recorded evidence and exact commands are in the playground findings.

## Follow-up: controlled Bash environment

The human confirmed that profile-dependent tools are not a requirement for this
setup. Preserving their initialization is therefore not an implementation blocker.
coderoom can remove BASH_ENV from the Codex child environment without changing
the parent environment. Codex's effective tool environment must also be controlled:
shell environment configuration can inject values after process inheritance.
Clearing only the launch environment is not proof that tool launches lack BASH_ENV.
The current evaluator checks coderoom's own environment; child-only sanitization
must not silently be treated as evidence of that same environment. Any relaxation
needs a concrete contract for the execution environment being validated.

In the inspected 0.163.0 built-in exec path, shell selection remains either
account discovery or a model-selected shell type. No supported Bash-only setting
was found. `allow_login_shell=false` enforces non-login behavior, not shell type;
SHELL does not override account discovery. Bash instructions are best effort.
Approval policy can refuse other wrappers when asked, but commands that Codex
executes without requesting approval never pass through that filter. Enforcing
Bash for every command would require an upstream shell restriction or a separately
designed execution boundary; neither is supplied by the current adapter.

## Agreed direction for later implementation

Enforce non-login execution with `allow_login_shell=false`, remove inherited
BASH_ENV from the Codex child environment and prevent Codex environment settings
from reintroducing it. Supply a Codex instruction to choose Bash for shell calls.
The human accepts that Codex may select another shell; a Bash-only execution
boundary is not required. Setting SHELL to Bash may be a convention, but cannot
replace the instruction or be counted as changing default shell discovery.

Preserve actual backend command/cwd evidence and existing evaluator decisions.
Supported Bash requests can auto-approve; other wrappers remain subject to their
current checks. Do not infer Bash from the launch configuration or rewrite
reported commands. No parser broadening, shell restrictions or new queue are
part of this scope. Measure subsequent approval reasons before claiming savings.

For implementation, use existing process argument/environment construction and
thread startup instructions. Inspect precedence of Codex environment settings
before choosing the exact BASH_ENV override. Keep the parent environment and
global user config unchanged. Preserve conservative parent-environment checks
in the evaluator; do not relax them merely because the child is sanitized.
Cover launch/custom-command behavior, instruction composition, environment
precedence and fallback to review. The custom-command test/replay seam must not
receive unexpected Codex-specific arguments. Reuse the observed live Bash
approval cases for backend-path verification. No production implementation is
authorized by this design discussion; the human requested it for later.

## Alternative checked: historical MCP Bash replacement

The human supplied a summary recommending `features.shell_tool=false` plus
`@openai/codex-shell-tool-mcp`. This refers to a real experimental package:
[upstream introduction, November 2025](https://github.com/openai/codex/pull/7005).
It replaces the shell tool with an MCP server backed by patched Bash; it is not
a shell-selection option for the built-in executor. The earlier statement that
no Bash-only setting was found was specifically about that built-in path.

[Upstream removal, February 2026](https://github.com/openai/codex/pull/12632)
deleted the MCP server and described retaining the npm package as patched shell
assets. A recursive GitHub tree query of `rust-v0.163.0` on 2026-11-22 found no
`shell-tool-mcp` paths. Therefore the historical configuration is not established
as usable with our pin; do not add it to global or process configuration.
No package was installed or executed for this check.

A replacement MCP shell would also require separate approval integration:
our adapter currently normalizes only command-execution, file-change and
additional-permissions approval requests, not MCP elicitation requests. Its
compatibility with coderoom's policy/evidence flow cannot be assumed. Retain
the smaller agreed built-in-executor approach rather than adopting this retired
experimental server solely to choose Bash.

## Bounded support for the main Unix shells

The human proposed preparing for both Bash and zsh rather than relying solely
on a Bash preference. Recommend explicit supported invocation forms for Bash,
zsh and a known `/bin/sh` implementation, with unknown shells retaining review.
Reuse the existing wrapper dispatch; no shell-plugin framework is needed.

| Shell | Intended invocation | Startup requirement |
| --- | --- | --- |
| Bash | non-interactive, non-login `bash -c` (optionally `--noprofile --norc`) | Control BASH_ENV and other existing startup/function/option checks in the effective environment |
| zsh | non-interactive, non-login `zsh -f -c` | Validate unavoidable system zshenv; `-f` alone does not eliminate it |
| sh | non-interactive, non-login `sh -c` | Establish the installed implementation and its startup behavior; do not generalize to every executable named sh |
| Other shells | unchanged | Human review until a concrete requirement justifies support |

The [zsh startup documentation](https://zsh.sourceforge.io/Doc/Release/Files.html)
states that system zshenv always runs, its installation path can vary, and a
newer `.zwc` compiled file can replace a startup source file. It can also alter
startup options, so `-f` is not a guarantee against arbitrary system startup
code. Existing `zshStartupSafe` checks only source text at two common locations;
it does not establish compiled-file or custom-installation coverage. Those are
concrete gaps to resolve before claiming complete zsh startup validation. Avoid
interpreting arbitrary system scripts: retain review unless the actual startup
source is known absent/inert. Inspecting or trusting executable system startup
is a separate scope decision.

The evaluator already accepts exactly `zsh -f -c` under its current checks, but
Codex 0.163.0 only emits `-c` or `-lc` for its built-in zsh invocation. Merely
asking it to run `zsh -f -c` inside that tool creates an outer `zsh -c` first;
the outer shell's startup still runs. Passing flags in the model's `shell` path
is not an established supported interface. A usable zsh path therefore needs
backend support for startup flags or verified control of its actual outer
shell startup behavior. Do not rewrite approval evidence to hide the outer shell.

Next implementation remains the small non-login/Bash-environment increment.
For a subsequent zsh increment: first resolve actual launch control without
new live turns or prototypes until their scope is agreed; then cover exact
supported flag forms, compiled/custom startup sources and nested outer shells
with focused evaluator and backend-path tests. Keep the shared literal-command
subset, authoritative cwd and Session decision/cancellation ownership unchanged.
Native Windows shell support needs a separate grammar/startup design if required;
PowerShell `-NoProfile` alone would not make the existing Bash parser suitable.

### Prefer POSIX sh for portable command guidance

The human proposed sh as the common instruction target. This is a reasonable
smaller preference for the supported literal POSIX command subset: it avoids
requiring Bash-specific syntax or Bash availability. Verify `/bin/sh` exists and
resolve its implementation on supported hosts; a POSIX shell interface does not
guarantee the same executable or startup behavior everywhere. Existing policy
already accepts `sh -c` under its environment/executable/body checks.

For Codex, an explicit per-call shell selection may reach sh directly, as Bash
did in the experiment; sh selection still needs verification. For Claude, asking
the Bash tool to execute `sh -c` may merely add an inner shell. Do not claim it
controls the outer startup environment or establishes shell parity between
backends. Prefer guidance to write POSIX-compatible commands; configure a direct
sh launch where the backend supports it. Treat portable command syntax and
control of the actual execution shell as separate requirements.
