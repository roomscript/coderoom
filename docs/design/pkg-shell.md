# Package design: internal/shell

## Scope

`internal/shell` provides the synchronous process runner for prompt-language
shell statements and supporting executable metadata validation. It has no
dependency on the TUI, room, session, or prompt-language parser.

The caller owns concurrency and presentation. The TUI integration calls the
runner through a Bubble Tea command so execution does not block the update
loop, then maps the completed result into a canonical room command record. The
CLI application context is passed into the UI, which derives a child context
used by shell executions. The UI tracks active local executions and shutdown
cancels that context, prevents new executions from starting, and waits until
the active runners have terminated and reaped their processes.

## Execution

The runner invokes:

```text
/bin/sh -c <program>
```

The process:

- runs in the caller-provided working directory
- inherits the coderoom process environment
- captures standard output and standard error separately
- runs in its own process group, which is terminated when the supplied context
  is cancelled so pipeline children do not outlive the shell
- bounds the wait for inherited output pipes after the root shell exits, then
  terminates any remaining background descendants in the process group

This targets the Linux and macOS platforms currently supported by coderoom.

## Result

Every invocation returns a result containing:

- `Status`: `success`, `failure`, or `cancelled`
- `ExitCode`: present when the program exits normally, including non-zero exits
- `Stdout` and `Stderr`: captured independently
- `Err`: set for process-start failures and context cancellation

A non-zero program exit is a normal completed process result, not a runner
error. Its status is `failure`, its exit code and output are retained, and
`Err` remains nil.

## Non-goals

This package does not:

- parse `/shell` syntax
- render command results
- provide user-facing cancellation commands
- sequence prompt-language statements
- apply output limits or persistence

## Executable metadata validation

`CheckSystemExecutable(path string) error`, in `executable.go`, is shared by
Codex dependency verification and shell approval validation. It resolves symlinks
and requires a regular file in `/bin`, `/usr/bin`, or
`/usr/lib/cargo/bin/coreutils`, without group or other write permission. It never
executes a candidate. The former single-helper `internal/executable` package
has been removed.

The helper also checks ordinary utilities used by shell commands. Command lookup
and executable permission bits remain the callers' responsibility. `Run` does
not acquire this restriction: explicit human shell statements retain their
current execution semantics.

Direct table-driven tests cover missing paths, outside-system files, directories,
and links resolving inside or outside system directories. A private pure
predicate covers directory and permission variants without writing fixtures into
system directories. Existing caller tests continue to cover their decisions.
