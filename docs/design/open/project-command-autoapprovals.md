# Project command autoapprovals

Status: proposal, 2026-12-05. No production implementation authorized. Product
choices below remain open; this work precedes approval history #81 and audit #82.

## Problem and requested outcome

Repeated project commands still require human approval even when the human
already knows and trusts them. A project-local allowlist should express that
authorization directly, making its effect easier to assess before expanding
decision history and persistence.

Proposed name: `.coderoom/grants.tsv` (replacing the earlier
`autoapprovals.txt` and `command-approvals.txt` suggestions). Grants currently
cover shell commands only; the general filename does not introduce other grant
types. Each row has a command field and an optional dependency-list field,
separated by one tab. A command-only row has no dependency condition beyond
the grants file itself. Example (the column separator is a literal tab):

```text
make check
pytest %s
make check	Makefile
make verify	Makefile scripts/verify.sh pyproject.toml
```

These illustrate separate rules. Configuring both unconditional and conditional
`make check` rules makes the condition ineffective under any-match semantics;
recommend rejecting duplicate command patterns rather than relying on ordering.
Recommend blank lines and whole-line `#` comments only, with no header row or
inline comments. This keeps command `#` and `:` characters unambiguous. Reject
extra tab-separated fields and literal tabs/newlines inside either field; no
TSV quoting or multiline records in the initial grammar. Dependency-free rows
may omit the tab or have an empty second field.

## Observed implementation

`internal/approval.Policy.Evaluate` dispatches normalized file, command and HTTP
operations. The shell evaluator parses syntax and approves a bounded subset;
arbitrary test/build execution currently requires review. It already validates
cwd and selected non-login shell wrappers without executing candidate commands.
Codex and Claude supply command/cwd evidence through their adapters.

Session evaluates policy before its existing manual FIFO. It translates policy
outcomes into offered backend choices and automatic approval is accept-once.
Cancellation checks and adapter lifetime remain authoritative. There is no need
for a second approval listener, queue or worker.

`internal/config` loads participant config once at startup and fingerprints its
sources. The CLI passes config and the approval policy into Session separately.
`approval.CheckIgnored` demonstrates a bounded Git query with a controlled child
environment; watched-file checks need their own tracked/clean semantics.

## Recommended matching boundary

Treat entries as explicit human grants, not as evidence that commands are safe.
Use the existing shell parser to match one literal command invocation, with
authoritative cwd equal to the project root initially. Reuse validated wrapper
unwrapping so `/bin/sh -c 'make check'` can reach the same rule without accepting
arbitrary login startup code. Unknown cwd or unsupported wrappers require review.

Exact entries permit only the configured executable and argument sequence;
spacing/quoting normalization may preserve equivalent literal arguments. A final
`%s` permits additional literal arguments at a token boundary: `pytest tests/`
matches; `pytest-other` does not. Reject `%s` elsewhere. Do not treat it as a raw
string prefix authorizing `pytest; other-command`. Parse compound commands and
evaluate each invocation separately; one matching prefix cannot grant the rest.
Substitutions, redirections, assignments and background execution remain outside
the proposed grant grammar and require human review. Whether bare `pytest`
matches `pytest %s` needs an
explicit grammar decision; recommend allowing zero or more additional arguments.

Confirmed composition requirement: for a supported wrapper such as
`sh -c 'cmd1 ; cmd2'`, both invocations must be covered before the whole request
can be automatically approved. If cmd1 has a grant but cmd2 does not qualify,
the entire request goes to human review; no partial response or execution is
issued. A missing grant is not an automatic decline. If both have applicable
grants, all dependencies are clean and wrapper/cwd checks pass, approve the
request once through the existing Session path. Evaluate every invocation even
in conditional branches; do not run commands to discover which branch executes.
Whether existing built-in rules may cover an invocation without an explicit
grant depends on the additive/replacement decision below. Wider composition,
including pipelines and cwd-changing sequences, needs explicit boundaries;
this example does not authorize every shell construct.

Literal arguments can still alter the configured program's behavior. For example,
pytest options can load plugins and make can execute project recipes. The grant
authorizes those effects within its matched scope; matching is not a sandbox.

Use the tab-separated fields above rather than parsing a colon inside commands.
A nonempty dependency field contains one or more space-separated project-relative
file paths. Every listed file must pass the cleanliness check;
this is an AND condition, not a choice among files. No globbing or outside paths.
Paths containing whitespace need a separately agreed quoting rule; the initial
recommendation is to reject them rather than invent another quoting language.

## Watched files and configuration ownership

Confirmed: staged and unstaged cleanliness applies to every dependency and to
the command-approval file itself, including at startup. Check against HEAD at
each evaluation: both index and worktree must be unchanged. Missing, untracked,
ignored, unmerged, renamed or
unreadable targets, missing HEAD and Git errors require human review. Include mode
changes; do not let opposing staged/unstaged changes cancel each other out.
Require a regular contained file rather than following an unchecked symlink.

The command-approval file is an implicit dependency of every rule. A staged or
unstaged change to it disables every grant from this file, including otherwise
unconditional entries. A new file cannot grant approval until committed. For an
explicit dependency list, any changed dependency makes the rule ineligible; whether
that also disables unrelated rules remains an open product choice below.

A clean dependency list establishes only those files' states, not the state of
unlisted included makefiles, scripts, tests or dependencies. The condition means
precisely the configured files are unchanged, not that the whole command's
behavior is unchanged. For example, listing Makefile and two scripts checks all
three; listing only Makefile does not implicitly include the scripts it invokes.
Other participants can change files after inspection; existing shared-worktree
and backend enforcement boundaries remain. Do not claim atomic check/execution.

Recommend loading rules once at startup, with no automatic reload. Changes to
the allowlist must not install new grants while agents work. Protect the file
from existing automatic file-write approval, and check its startup fingerprint
before using its rules: a changed/deleted file disables these grants until
restart. This startup snapshot/removal condition is a recommendation, separate
from the confirmed Git cleanliness requirement. Whether newly committed rules
become available immediately or require restart remains to be agreed. Missing
file means no new grants; malformed present config should produce a path/line
diagnostic.

## Decisions awaiting clarification

1. Is this additive to current automatic shell rules, or does it replace them?
   File and HTTP policy behavior should be discussed separately if replacement
   is intended to affect them too.
2. Does a changed watched file disable only its rule or all allowlist rules?
   Independently, a failed condition must not silently fall through to an
   unconditional duplicate or another automatic path for that same request.
3. Confirm matching/grammar recommendations, particularly literal arguments,
   root cwd, zero-argument wildcard matching and paths containing whitespace.
   Multiple dependencies and Git cleanliness of the rule file are confirmed.
4. Confirm `grants.tsv` and the two-column grammar, and whether committed edits
   require restart or reload.

No implementation decision depending on these answers is settled here.

## Implementation outline after agreement

1. Parse and validate the optional file through the startup configuration path;
   pass immutable rules and source identity through existing construction options.
2. Extend command evaluation with one rule-matching step at the agreed priority.
   Keep parsing/matching pure; isolate filesystem/Git checks in named helpers.
   Reuse validated wrapper handling without weakening existing checks.
3. Preserve Session's accept-once choice checks, FIFO and cancellation/shutdown
   behavior. Supply stable reasons for match, dirty dependency and invalidated
   configuration using existing diagnostics; do not implement #81/#82 here.
4. Prevent automatic edits to the allowlist, and enforce startup-fingerprint
   invalidation without a watcher, cache, lock or reload worker.
5. Test exact and wildcard matches, executable/token boundaries, wrappers/cwd,
   compound commands with all/some/no invocations covered, unsupported syntax,
   duplicate patterns, malformed grammar, staged and
   unstaged changes separately and together, multiple dependencies (one dirty is
   sufficient), untracked/deleted targets, Git errors, dirty/untracked rule files
   at startup, allowlist invalidation and cancellation. Verify eligible requests bypass the
   human listener while ineligible ones still enter the same FIFO.
6. Run focused config/approval/Session tests, required repository checks and
   `git diff --check`. Update policy docs; discuss any human-summary changes first.

The smallest useful design extends existing config and policy boundaries.
Broadening the built-in shell vocabulary alone would not express project-specific
authorization or watched-file conditions. An external rules engine adds no
necessary consumer for this scope.
