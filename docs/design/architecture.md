# coderoom: Architecture

## Overview

A coderoom session consists of multiple AI agents sharing a git worktree. The repo is the shared workspace. `git diff` is the shared language of change.

The Session Controller is the central orchestrator. All commands, messages, and state changes flow through it.

---

## Component Map

```
+-----------------------------+
|         Terminal UI          |
| shared / private views       |
+--------------+--------------+
               |
               v
+-----------------------------+
|      Prompt Interpreter      |
| language, workflows, events  |
+--------------+--------------+
               |
               v
+-----------------------------+
|       Session Controller     |
| commands, routing, policy    |
+--------------+--------------+
               |
       +-------+-------+
       |               |
       v               v
+-------------+   +----------------+
| Agent       |   | Sandbox        |
| Registry    |   | Controller     |
+-------------+   +----------------+
       |               |
       v               v
+-------------+   +----------------+
| Agent       |   | chroot / net   |
| Runtime     |   | policy         |
+-------------+   +----------------+
       |
       v
+-------------+
| CLI Backend |
+-------------+
```

---

## Components

### 1. Terminal UI

- Shared room view (all agents + user)
- Private agent tabs
- Session participants with status indicators
- Command input

The intended UI boundary is raw input and structured intent sent to
`internal/interpreter`, with interpreter snapshots and events rendered by the
terminal. The interpreter parses input through `internal/promptlang`, owns
application workflows and the canonical room projection used for execution,
and serializes commands sent to the session controller.

The staged-submission cutover is complete: send, broadcast, and handoff
planning, frozen recipients, readiness requirements, lifecycle readiness, source selection,
dispatch, and interrupt coordination belong to the interpreter's `stageWorkflow`.
Startup and maintenance participants can be frozen recipients. Staging waits
for actual readiness, including StartupReady; interrupts cancel active turns
and continue waiting for startup. Unknown and crashed direct targets have
distinct errors. Handoff output waits apply only to active turns.
The TUI presents detached stage snapshots and invokes atomic edit, discard,
and interrupt operations through Bubble Tea commands. Its staged composer owns
text, status, focus, and approval-overlay presentation only.

The interpreter owns canonical transcript records. The TUI receives detached,
ordered `TranscriptChanged` deltas for records and stream/departure metadata,
and `StateChanged` snapshots for participants, approval, and stage presentation.
The construction-time observer receives an initial `StateChanged`, then all
application events in order. The UI consumes that queue without snapshot
queries. Snapshot records are for inspection, not a second transcript delivery
path. Input, shell, and loop semantic events do not echo
records already delivered through transcript deltas.

The TUI owns rendering, composer, focus, scrolling, and approval presentation.
The composer caches wrapped rows per logical line and renders only its visible
window. Edits reuse unchanged lines; terminal width changes invalidate wrapping.
Textarea still owns editing and performs its own internal render during updates.
Help formatting, startup tips, debug output, and event-formatted notices remain
presentation records. A deterministic index table translates canonical record
indices around those local notices, including open stream indices; it never
reconciles independent application projections. The TUI has no session observer,
room actor, or live session query. Handoff source markers and audits arrive from
the same canonical room used for execution.

Normal architecture tests use `go list` to reject direct production UI imports
of session/agent packages and transitive interpreter dependencies on UI,
Bubble Tea, Bubbles, or Lip Gloss (including legacy module paths). The execution
compatibility API has been removed; the TUI constructs no session commands and owns no registry, shell execution, or loop workflow state.
The CLI constructs and owns the interpreter lifetime; the TUI receives that
interpreter and its preinstalled observer queue, and closes only that queue.
Approval presentation consumes interpreter DTOs, and transcript renderers read detached command and file-change
details through interpreter helpers. Production UI packages import neither
`internal/session` nor `internal/agent`.

---

### 2. Prompt Interpreter

UI-independent application layer. Responsible for:

- Parsing and executing prompt-language statements
- Owning room-scoped command definitions
- Using one native definition catalog for statement dispatch and help metadata;
  debug display statements dispatch interpreter requests for front-end execution
- Executing shell-backed commands
- Coordinating bounded loops
- Coordinating pending barrier batches and interrupt-and-dispatch
- Owning the canonical room projection used for handoffs
- Exposing observable events and snapshots to front ends
- Preserving serialized session dispatch

The public interpreter now delegates to `internal/interpreter/monolith` during
command migration. The monolith remains the single execution, transcript,
publication and shutdown owner. Shared `internal/interpreter/api` contracts keep
front-end methods, events and snapshots stable; `runtime` and `std` remain command
contracts and modules. The new interpreter selects `/who`, `/shell`, addressed sends, broadcasts and handoffs and owns
preparation, lifecycle identity/state, readiness, completion acceptance and cleanup.
It uses the monolith's `Schedule` to run its own algorithm on the shared lane,
then calls `AdmitCommand` and `CommandSubmission` publication methods explicitly.
The new interpreter also selects accepted-input routing and submission versus
operation failure events. The monolith publishes those supplied outcomes in causal
order without send-specific acknowledgement policy.
Command invocations compose `runtime.Delivery` for subscription, launch, single
terminal-event acceptance and cleanup. Commands retain construction, departure
policy, validation and formatting. `SessionExecution.Subscribe` observes only its
invocation; `Execute` accepts the actual opaque Session command. The stream emits
ExecutionCompleted with the Session execution ID, error and optional actual routing,
or ExecutionFailed for host/protocol failures. Delivery requires routing; ordinary
command completion does not fabricate it.
No routing template or alias correlation is required. The monolith supplies
capabilities and canonical publication; it stores no
migrated lifecycle and receives no command-orchestration callback.
All public commands use modular dispatch. The SubmitCommand bridge is removed;
direct legacy dispatch, handlers, workflows and their module runner are removed.

Native sends remain serialized, with terminal events scoped to the owning
invocation. Session owns participant availability; the former SubmitCommand
primary-reservation wrapper is removed.
Queued completion work lets the new
interpreter settle its lifecycle during the delivery burst. The monolith publishes
accepted input records before causal Session events, then terminal outcomes.
After admitted execution and queued results drain, a shutdown hook lets the new
interpreter close its remaining lifecycles before publication closes. Context
cancellation uses the same hook. The new interpreter now owns visible stage
retention, admission and atomic edit/discard/interrupt. The lifecycle supplies
collected readiness facts and an atomic discard boundary. Participant callbacks
collect facts and queue advancement; the new interpreter advances runtime on the
same serialized lane as stage retention, removal, settlement and shutdown. Runtime
has no private advancement worker or lifecycle mutex. The monolith only
projects the detached stage into canonical snapshots, executes cancellation and
falls back to its existing stage operations when the new interpreter has none.
Successful cancellation does not imply readiness, and retries target only failed
aliases. Public addressed sends now use this path. Direct sends report their submission
outcome after delivery and dispatch publication; waiting sends acknowledge on
retention and report later failures separately. User command definitions and loops
remain fallback, with unchanged loop delivery behavior.

Handoff uses `Context.History.LatestOutput(alias)` for a detached canonical read
inside Go, after staging satisfies participant and source-turn prerequisites.
WaitFor and ToInform both require propagated completion; Session facts identify
the last completed turn separately from current or aborted work,
and the interpreter feeds projected completion facts from the existing room
observer into runtime before queuing advancement. History owns no readiness or
subscription policy. Std fills the retained Session command's Source. Session's audit preview reaches
the UI through canonical room projection. No extra transcript,
Session observer, preparation phase or generic readiness gate is introduced.

This arrangement is temporary. New invocation lifecycle and staging
orchestration belong to `internal/interpreter` and its runtime components.
The monolith exposes narrow admission, subscription, publication and lifetime
capabilities. Legacy dispatch, handlers, workflows, the module runner and
SubmitCommand are removed. Help metadata is owned by the public interpreter and
reads its runtime registry; registry unification is deferred. Transfer remaining
execution/publication capability implementations before removing the monolith
(checkpoint 9). Runtime mechanics remain driven by the interpreter throughout.

See [`pkg-interpreter.md`](pkg-interpreter.md).

---

### 3. Session Controller

Central orchestrator. Responsible for:

- Dispatching structured session commands
- Routing messages to agents or channels
- Enforcing policies (capabilities, initiative levels)
- Tracking session state
- Controlling agent lifecycle

The session controller is the sole mutator of participant runtime state. It
coordinates concurrency, owns reader goroutines, and prevents invalid
transitions (for example, sends while a turn is already in flight).

---

### 4. Participant Registry

Tracks all participants in the session:

```
alias, backend, role, capabilities, initiative, status, color
```

The registry assigns each accepted participant a deterministic color. Colors
are monotonic and are not reused after removal during the session; participants
retain the assigned value as part of their identity for snapshots and history.
Neither the interpreter nor the UI selects participant colors.

Status values and their meaning:

| Status | Description |
|--------|-------------|
| `starting` | `Start()` has been called; the process is not yet confirmed live. |
| `attached` | Process is live and the agent is bound, but `AgentReady` has not yet been dispatched. `/remove` and sends are rejected in this window. |
| `idle` | No turn is active. `StartupReady` must also be set before messages can be delivered. |
| `keepalive` | Backend maintenance request in flight. No user turn is active, but the participant is temporarily non-sendable and occupies the request lane. |
| `preparing` | Committed to a send; anchor stream being established. |
| `working` | Turn in flight; agent is processing and streaming output. |
| `crashed` | Agent process exited unexpectedly. |

Session exposes `Participant(alias)` and `Participants()`, both returning
`participant.View`. The list is one locked snapshot of all registered
participants. Views carry actual status, explicit startup readiness, and turn
identity without agent handles or stream bookkeeping. Shared pure predicates
support recipient selection and execution guards; Session remains the lifecycle
and delivery authority.

The participant is the stateful runtime entity. Beyond identity and coarse
status, it carries active-turn runtime state used by the session and UI (for
example, tracked open streams while the participant is working) and enforces
runtime invariants for legal transitions.

Normal transitions include:

- `starting -> attached -> idle`
- `idle -> preparing -> working -> idle`
- `idle -> keepalive -> idle`

The UI may render `keepalive` distinctly in the participant list, but it does not create
its own shared-room transcript record.

---

### 5. Agent Runtime

Manages CLI processes:

- Start and stop
- Send input to the process
- Capture and parse output
- Detect crashes and restart if needed

Agents are treated as managed processes, not API clients.
They are transport adapters with minimal internal state beyond buffering and
protocol handling.

---

### 6. Backend Adapters

Thin wrappers for each supported CLI tool. Interface:

```
start()
send_message(text)
read_output() -> text
stop()
```

Backends are treated as black boxes. Adapters handle tool-specific I/O quirks. Supported backends: Claude Code, Codex, Aider.

An adapter is intentionally stateless at the workflow level: it does not own
session or participant semantics. Runtime meaning is added one layer up by the
participant and session controller.

---

### 7. Sandbox Controller

Each agent runs inside a sandbox that constrains what it can access at the OS level. coderoom does not attempt to intercept decisions made inside the CLI tool itself. Instead, it defines the boundary within which the CLI operates.

Sandbox constraints:

- **Filesystem**: chroot or equivalent, scoped to the worktree and permitted paths
- **Network**: outbound connections restricted by policy (e.g. allow registry/CDN, deny arbitrary egress)

The sandbox is configured per agent at launch, based on the agent's role and capabilities.

Agent actions and approval requests are handled in the private channel between the human and that agent. The shared room shows only a flag when an agent requires attention:

```
[hopper requires attention]
```

The human reviews and responds in the private tab. Other agents are not exposed to the operational detail.

---

### 8. Message Router

Routes messages across channels:

- `shared`: broadcast to all agents and user
- `private`: user to one agent (includes reasoning and approval flows)
- `system`: internal session events

Rules:
- Shared room is the primary coordination layer
- No hidden agent-to-agent channels
- Reasoning and approval requests stay in private channels
- Shared room shows attention flags, not operational detail

---

### 9. Policy Engine

Controls what each agent is permitted to do at the session level:

- Independently configured capabilities and permissions
- Initiative behaviour enforcement
- Risk boundary checks

Filesystem and network constraints are enforced by the Sandbox Controller at the OS level, not by the Policy Engine intercepting CLI behaviour.

`internal/approval` evaluates one typed file, shell or HTTP operation and returns
an explicit Approve, Decline or Review outcome with a stable redacted reason.
Files retain project containment and protected/ignored-write checks. Approval
decisions are independent of participant role; separately configured capability
enforcement remains unchanged. The
mvdan shell parser validates every branch of the supported literal read-command
subset, contained cd and supported wrappers. Local executable, environment and
Git configuration checks are active in the default application wiring; unsupported
syntax, unknown cwd or startup behavior goes to human review.

GET screening invokes optional local Gitleaks with bounded input/time, isolated
configuration and redacted results. Capability discovery supports both modern
stdin and Ubuntu detect --pipe; version formatting does not gate eligibility.
Raw/decoded inline suppression markers require review as incomplete validation.
Missing installation means review; a complete
clean scan approves once; findings and validation failures require human review with a redacted explanation. Screening
covers URL data and explicit outbound inputs, not proof of all implicit backend
traffic. Dynamic data remains incomplete validation. Redirect capability alone
does not prevent approval: scanning covers reported outbound data, without
inspecting subsequent destinations or response content, and cannot detect every secret.
The evaluator never executes candidate shell commands or sends candidate HTTP.

Session supplies project scope and cancellation, translates
outcomes into backend responses, records reasons and scanner identity, and
retains its single FIFO human queue. Adapters own normalization and protocol
responses. Claude Bash currently lacks current-cwd evidence. WebFetch and supported
literal curl GETs with redirect following use the same reported-data screening.
Redirect interception is not required for automatic approval. Queue observers run
outside locks through an ordered publication drain. See
approval-policy-test-cases.md for exact arguments, checks, replay and open work.

For manual file changes and commands, the FIFO publishes an authoritative settlement with
the request ID, participant alias and accepted choice (empty for withdrawal)
before promoting its successor. Resolution and cancellation arbitrate at the
hub boundary; a later cancellation cannot discard an accepted choice. Backend
read termination cancels the participant context, withdrawing pending reviews.
The room retains complete evidence in one approval record and updates its
decision in place. The compact box lists at most ten whole paths within half the
room height. File history viewports separately show at most ten whole file rows
and eight shared change-text lines, with evidence-specific counts and explicit
omission/inspection hints; editor transcripts retain the complete canonical
request and decision. Detached room presentation inputs survive settlement.
The compact box reserves choices and an omitted-file count. File-approval Page
Up/Down scrolls history; command approvals use the same paging and retain full
command, cwd and supplied explanation in history. Their compact box shows a
display-only shell-parser summary, the supplied explanation when present, and a
history hint. The hint and choices are reserved before bounding summary and
explanation rows with an ellipsis. Retained command headings include the complete
authoritative cwd (or explicit unknown cwd), without a separate cwd line.
Ctrl+O and history Ctrl+G
retain their inspection roles. Permission approvals use the same compact layout with
an adapter-supplied summary, optional explanation and `Full request in history`.
Their complete normalized scope, tool inputs or plan and actual decision remain
in the retained approval record. ApprovalRequest.Presentation separates summary,
supplied explanation and supplemental evidence from backend details and policy
operations. Room derives one detached presentation for history and interpreter;
history composes the explanation once, with command cwd in the heading. Interpreter
exposes Summary, Explanation, Evidence and Paths; UI stores one kind for layout.
Presentation never affects policy or the diagnostic request digest. See
`open/approval-reading-experience.md` for the agreed UX and scope.

---

## Execution Model

### Shared Worktree

All agents operate on the same git worktree. There is no patch synchronisation problem: `git diff` gives every agent and the user a consistent view of current changes. Agents interact with git directly through their CLI tools. coderoom does not wrap or duplicate git commands.

### Direct File Editing

Agents modify files directly, subject to sandbox constraints. The human retains control through git: staging, reverting, and committing happen outside the room in a normal terminal.

---

## Event Model

The system operates via discrete events. This enables replay, debugging, and session persistence.

```
SessionCreated
AgentInvited
AgentReady
MessageSent
CommandIssued
FileChanged
AgentCrashed
AgentRestarted
DecisionRecorded
```

Events are appended to `events.jsonl` in the session directory.

---

## Session State

Session state is persisted under `.coderoom/room-name/`, allowing multiple rooms per repo and rooms that reference paths outside a single repo.

```
.coderoom/
  <room-name>/
    session.json      # agents, roles, permissions, current task
    events.jsonl      # append-only event log
    decisions.md      # human-approved decisions
    agents/           # per-agent context and scratchpad
```

State includes: agents, roles, permissions, messages, decisions, and a reference to the current repo state.

---

## Runtime Flow

```
User: /task "Fix OAuth refresh test"

ada (builder):     proposes plan
turing (reviewer): critiques the approach
User: @ada proceed
ada:               implements fix (modifies repo)
User: @turing review diff
turing:            reviews using git diff
[hopper requires attention]
User: (private tab) approves test run
hopper:            executes tests, reports result to shared room
```

---

## System Model

```
agents      = managed processes
roles       = behavioral contracts
aliases     = interaction identity
messages    = routed events
git         = shared state
diff        = change context
sandbox     = OS-level boundary
controller  = session authority
participant = stateful collaborator
agent       = stateless transport adapter
human       = final decision-maker
```

---

## Open Questions

- Agent lifecycle: pause/resume without losing context
- Autonomy escalation: criteria for granting higher initiative
- Multi-session or distributed setups
- Sandbox implementation: chroot vs container vs namespace isolation
- Network policy granularity: per-agent or per-role
