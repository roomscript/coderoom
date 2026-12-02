# POC: Codex non-login Bash and approval reachability

Date: 2026-11-22. Scope agreed with the human: six short model turns on 0.163.0,
disposable project, no production changes. Research and alternatives:
[Codex shell startup](../design/codex-shell-startup.md).

## Setup

Runner: `playground/codex-shell-startup/main.go`. It reuses the production Codex
stdio adapter and public Session APIs, including the actual approval listener,
policy, response mapping and process shutdown. It creates `sample.txt` containing
`probe-ok` and an empty `sub/`, then removes the project on exit. No user startup
files, global settings, account shell or production defaults were changed.

Both launches used `npx --yes @openai/codex@0.163.0`, model `gpt-6.1-sol`, low
reasoning, `on-request` approvals and a read-only sandbox. Initialize reported
0.163.0 for both processes. Installed CLI 0.171.0 was not used for generation.
The second launch additionally passed `-c allow_login_shell=false`. Existing
authentication and other Codex configuration were inherited.

Initial launches failed before generation: the sandbox blocked the Snap-based
launcher, then the CLI rejected `--ask-for-approval untrusted` (it advertises
only on-request and never). These consumed no model turns. The successful run
was outside the outer sandbox with on-request mode. Bash sample reads and the
compound command explicitly requested escalation solely to reach the approval
path. Omitted-shell `ls` used the default sandbox.

## Results

Sanitized metadata and output: [recorded results](codex-shell-startup-0.163.0.json).
`<project>` replaces the disposable root. No raw protocol, account identifiers,
startup contents or environment values are included.

| Turn | Login disabled | Tool arguments | Actual command / result | coderoom approval |
| --- | --- | --- | --- | --- |
| 1 | no | `ls`, shell/login omitted | `/bin/zsh -lc ls`, exit 0 | No request |
| 2 | no | `cat sample.txt`, Bash, login false, escalation | `/usr/bin/bash -c 'cat sample.txt'`, exit 0 | Approve, `shell.supported` |
| 3 | yes | `ls`, shell/login omitted | `/bin/zsh -c ls`, exit 0 | No request |
| 4 | yes | `cat sample.txt`, Bash, login false, escalation | `/usr/bin/bash -c 'cat sample.txt'`, exit 0 | Approve, `shell.supported` |
| 5 | yes | `cd sub && ls`, Bash, login false, escalation | `/usr/bin/bash -c 'cd sub && ls'`, exit 0 | Approve, `shell.supported` |
| 6 | yes | `ls`, Bash, login true | Tool rejected, no command execution | No request |

All six model turns completed. The sixth reported the rejection and did not
retry. Inspection of only the two experiment rollouts confirmed exactly six
`tools.exec_command` calls (inside the model's `exec` tool), including the final
`login:true` call and the tool error:

```text
login shell is disabled by config; omit `login` or set it to false.
```

The three Bash approvals passed through Codex normalization and Session's policy
listener, which logged automatic Approve with `shell.supported`. The harness
did not supply any manual decisions. All five emitted commands carried the
disposable project as authoritative cwd. For turn 5, `cd sub` is part of the
command evaluated from that cwd; this is not a claim that a later call inherits
its directory.

The two `ls` executions are backend execution evidence only: Codex did not ask
coderoom to approve them. They establish wrapper selection, not automatic policy
coverage or policy bypass protection.

## Local policy controls

Fixed controls never execute candidates. Both Bash supported bodies approved.
Both zsh forms reviewed with `shell.startup_unvalidated` on this host. Bash
`-lc` reviewed with `shell.wrapper_unsupported`; shell redirection and a loop
reviewed with `shell.syntax_unsupported`. Setting BASH_ENV to a fabricated
nonexistent path caused review with `shell.startup_unvalidated`; its previous
value was restored without logging it. Startup files were not inspected.

The final runner asserts these outcomes with `-controls-only`; this was run
after the six live turns without further generation. The initial live runner's
fallback would have accepted manual reviews, but none occurred. The retained
runner declines manual reviews instead, so a future run cannot mistake a harness
decision for automatic approval.

Focused existing evaluator, Session and Codex tests passed, including shell
decisions, wrapper arguments, startup variables and default Session shell policy.
The playground runner builds, and `git diff --check` passed. No broad live
integration suite or production changes were needed.

## Conclusion and limits

The existing evaluator is reachable with real Codex non-login Bash evidence.
An explicit `login:false` already works without changing launch configuration.
Disabling login is enforced and changes the omitted-login default, but keeps the
account's zsh shell; it does not by itself solve the zsh review limitation.

Recommend retaining current production defaults for now. If Bash guidance is
desired, discuss a small participant-instruction convention first; it remains
best effort and policy must evaluate actual backend evidence. A hard non-login
default can be considered separately if the human accepts losing profile-based
initialization. There is no demonstrated need to broaden the evaluator or build
a startup-script trust mechanism from these results.

These six turns establish protocol behavior and reachability, not reliable
model adherence across tasks or a measured reduction in ordinary approval
volume. `ls` and `cat` worked; profile-dependent build tools, functions and PATH
availability were not tested. No 0.171.0 comparison was run.

## Reproduce

From the repository root (live command consumes up to six model turns):

```sh
go run ./playground/codex-shell-startup
go run ./playground/codex-shell-startup -controls-only
```

The live runner uses two five-minute Session contexts, closes each Session on
exit and deletes the disposable project. Codex owns its normal saved session
artifacts. It emits selected evidence only, and never auto-accepts requests
that the evaluator sends to human review.
