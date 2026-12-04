package ui

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/roomscript/coderoom/internal/interpreter"
	"github.com/roomscript/coderoom/internal/participant"
	"github.com/roomscript/coderoom/internal/promptlang"
	"github.com/roomscript/coderoom/internal/ui/room"
)

const (
	// marginH is the number of columns reserved on each horizontal side. Only a
	// left prefix is applied in View(); the right margin is implicit because
	// viewport, separator, and input are all sized to inner = width-2*marginH.
	marginH = 2
	// marginV is the number of empty rows below the input.
	marginV = 1
)

// Init starts the interpreter event listener; called once by Bubble Tea on startup.
func (m Model) Init() tea.Cmd {
	return tea.Batch(awaitUIMessage(m.observer.queue), m.room.Init())
}

// Update handles incoming messages and returns the next model state.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case tea.WindowSizeMsg:
		return m.handleResize(msg), nil
	case quitRequested:
		if m.quitting {
			return m, awaitUIMessage(m.observer.queue)
		}
		m.quitting = true
		return m, tea.Batch(m.shutdownApplication(), awaitUIMessage(m.observer.queue))
	case shutdownCompleted:
		return m, tea.Quit
	case debugViewRequested:
		return m.handleDebugView(), awaitUIMessage(m.observer.queue)
	case debugRowsRequested:
		return m.handleDebugRows(), awaitUIMessage(m.observer.queue)
	case interpreterEventMsg:
		next, cmd := m.handleInterpreterEvent(msg.event)
		return next, tea.Batch(cmd, awaitUIMessage(m.observer.queue))
	default:
		return m.handleNonSessionMessage(msg)
	}
}

func (m Model) handleNonSessionMessage(msg tea.Msg) (tea.Model, tea.Cmd) {
	if next, cmd, handled := m.handleStageOperationMessage(msg); handled {
		return next, cmd
	}
	switch msg := msg.(type) {
	case stageTakenForEditMsg:
		return m.handleStageTakenForEdit(msg), nil
	case stageDiscardedMsg, stageInterruptRequestedMsg:
		return m, nil
	case room.SubmitMsg:
		return m.submitToInterpreter(msg.Text), nil
	case room.ApprovalDecisionMsg:
		return m.handleApprovalDecision(msg)
	default:
		return m.forwardMessage(msg)
	}
}

func (m Model) handleStageOperationMessage(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	switch msg.(type) {
	case room.StagedEditMsg:
		if m.interpreterStagePresented {
			return m, takeStageForEdit(m.interpreter), true
		}
		m.room = m.room.ClearComposerStaged()
		return m, nil, true
	case room.StagedClearMsg:
		if m.interpreterStagePresented {
			return m, discardStage(m.interpreter), true
		}
		m.room = m.room.ClearComposerStaged()
		return m, nil, true
	case room.StagedInterruptMsg:
		if m.interpreterStagePresented {
			return m, interruptAndDispatchStage(m.interpreter), true
		}
		return m, nil, true
	default:
		return m, nil, false
	}
}

func (m Model) handleStageTakenForEdit(msg stageTakenForEditMsg) Model {
	if !msg.ok {
		return m
	}
	// A successful take may race with already queued snapshots. If the clear
	// snapshot has not arrived yet, ignore older non-nil snapshots until it does.
	m.preserveStageDraft = m.interpreterStagePresented
	m.room = m.room.ClearComposerStaged()
	if m.room.ComposeValue() == "" {
		m.room = m.room.SetComposeValue(msg.raw)
	}
	return m
}

func (m Model) submitToInterpreter(raw string) Model {
	if strings.TrimSpace(raw) == "" {
		return m
	}
	if m.submissionPending {
		if m.submissionAwaitingDispatch != raw {
			return m.restoreSubmittedComposer(raw)
		}
		m.submissionAwaitingDispatch = ""
	}
	if err := m.interpreter.Submit(raw); err != nil {
		m.submissionPending = false
		return m.restoreSubmittedComposer(raw)
	}
	m.submissionPending = true
	m.room = m.clearSubmittedComposer(raw)
	return m
}

func (m Model) handleInterpreterEvent(event interpreter.Event) (Model, tea.Cmd) {
	if next, cmd, handled := m.handleInterpreterPresentationEvent(event); handled {
		return next, cmd
	}
	switch event := event.(type) {
	case interpreter.UnknownCommand:
		m.releaseSubmissionGate()
		if event.Name != "" {
			err := event.Err
			if err == nil {
				err = promptlang.UndefinedCommandError{Name: event.Name}
			}
			m.room = m.room.AppendSystem(fmt.Sprintf("error: invoke /%s: %v", event.Name, err))
			return m, nil
		}
		m.room = m.room.AppendSystem("error: unknown command (type /help)")
		return m, nil
	case interpreter.InputRejected:
		m.releaseSubmissionGate()
		m.room = m.room.AppendSystem(formatInputRejection(event.Err))
		return m, nil
	case interpreter.SubmissionSucceeded:
		m.releaseSubmissionGate()
		m.stagedDispatchRaw = ""
		m = m.renderSubmissionSuccess(event.Statement.Value)
		return m, nil
	case interpreter.SubmissionFailed:
		m.releaseSubmissionGate()
		m = m.restoreFailedStagedDraft(event)
		m.stagedDispatchRaw = ""
		m.room = m.room.AppendSystem(formatSubmissionFailure(event))
		return m, nil
	default:
		return m, nil
	}
}

func (m Model) restoreFailedStagedDraft(event interpreter.SubmissionFailed) Model {
	switch event.Statement.Value.(type) {
	case promptlang.Send, promptlang.Broadcast, promptlang.Handoff:
	default:
		return m
	}
	if m.stagedDispatchRaw == event.Raw {
		return m
	}
	return m.restoreSubmittedComposer(event.Raw)
}

func formatSubmissionFailure(event interpreter.SubmissionFailed) string {
	if event.Code == interpreter.ErrorParticipantUnavailable {
		return "error: " + event.Err.Error()
	}
	switch action := event.Statement.Value.(type) {
	case promptlang.Invite:
		return fmt.Sprintf("error: invite %q: %v", action.Alias.Value, event.Err)
	case promptlang.Remove:
		return fmt.Sprintf("error: remove %q: %v", action.Alias.Value, event.Err)
	case promptlang.Cancel:
		return fmt.Sprintf("error: cancel %q: %v", action.Alias.Value, event.Err)
	case promptlang.PolicyEnable:
		return "error: policy: " + event.Err.Error()
	}
	return fmt.Sprintf("error: %s: %v", event.Operation, event.Err)
}

func (m Model) renderSubmissionSuccess(statement promptlang.Statement) Model {
	switch action := statement.(type) {
	case promptlang.Cancel:
		m.room = m.room.AppendSystem("[→ " + action.Alias.Value + "] cancel requested")
	case promptlang.PolicyEnable:
		m.room = m.room.AppendSystem("[policy] " + string(action.Name.Value) + " enabled")
	}
	return m
}

func (m Model) handleInterpreterPresentationEvent(event interpreter.Event) (Model, tea.Cmd, bool) {
	if next, handled := m.handleInterpreterTranscriptEvent(event); handled {
		return next, nil, true
	}
	switch event := event.(type) {
	case interpreter.StateChanged:
		next, cmd := m.presentInterpreterSnapshot(event.Snapshot)
		return next, cmd, true
	case interpreter.HelpListed:
		return m.renderHelp(event), nil, true
	case interpreter.ShellCompleted:
		return m, nil, true
	case interpreter.LoopStatus:
		return m, nil, true
	case interpreter.OperationFailed:
		m = m.restoreApproval(event.ApprovalID)
		m.room = m.room.AppendSystem(fmt.Sprintf("error: %s: %v", event.Operation, event.Err))
		return m, nil, true
	default:
		return m, nil, false
	}
}

func (m Model) handleInterpreterTranscriptEvent(event interpreter.Event) (Model, bool) {
	switch event := event.(type) {
	case interpreter.TranscriptChanged:
		m.room = m.room.ApplyTranscript(event.Delta)
		return m, true
	case interpreter.InputAccepted:
		m.stagedDispatchRaw = ""
		return m, true
	case interpreter.StagedInputDispatched:
		m.stagedDispatchRaw = event.Raw
		return m, true
	case interpreter.StagedInputDiscarded:
		m.stagedDispatchRaw = ""
		m.room = m.room.AppendSystem(event.Reason)
		m = m.restoreSubmittedComposer(event.Raw)
		m.preserveStageDraft = true
		return m, true
	default:
		return m, false
	}
}

func formatInputRejection(err error) string {
	var unknown promptlang.UnknownCommandError
	if errors.As(err, &unknown) {
		return "error: " + err.Error() + " (type /help)"
	}
	return "error: " + err.Error()
}

func (m Model) handleApprovalDecision(msg room.ApprovalDecisionMsg) (tea.Model, tea.Cmd) {
	if msg.ID == 0 || msg.ID != m.presentedApproval.ID {
		return m, nil
	}
	choice := msg.Choice
	if err := m.interpreter.ResolveApproval(m.presentedApproval.ID, choice); err != nil {
		m = m.restoreApproval(msg.ID)
		m.room = m.room.AppendSystem(fmt.Sprintf("error: resolve approval: %v", err))
		return m, nil
	}
	// The room hides the prompt on confirmation. Retain its identity so queued
	// snapshots cannot reopen it before authoritative clear or replacement.
	return m, nil
}

func (m Model) restoreApproval(id int64) Model {
	if id != 0 && id == m.presentedApproval.ID {
		m.room = m.room.ShowApproval(m.presentedApproval)
	}
	return m
}

func (m Model) forwardMessage(msg tea.Msg) (tea.Model, tea.Cmd) {
	var roomCmd tea.Cmd
	m.room, roomCmd = m.room.Update(msg)
	var toolboxCmd tea.Cmd
	m.toolbox, toolboxCmd = m.toolbox.Update(msg)
	return m, tea.Batch(roomCmd, toolboxCmd)
}

func (m Model) handleKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	raw := m.room.ComposeValue()
	var cmd tea.Cmd
	m.room, cmd = m.room.Update(msg)
	if !isSubmittedComposer(msg, raw, m.room.ComposeValue(), cmd) {
		return m, cmd
	}
	if m.submissionPending {
		m.room = m.room.SetComposeValue(raw)
		return m, nil
	}
	m.submissionPending = true
	m.submissionAwaitingDispatch = raw
	return m, cmd
}

func isSubmittedComposer(msg tea.KeyPressMsg, before, after string, cmd tea.Cmd) bool {
	key := msg.Key()
	return key.Code == tea.KeyEnter &&
		!key.Mod.Contains(tea.ModAlt) &&
		strings.TrimSpace(before) != "" &&
		after == "" &&
		cmd != nil
}

func (m Model) handleResize(msg tea.WindowSizeMsg) Model {
	m.lastSize = msg
	inner := max(msg.Width-2*marginH, 1)
	m.toolbox = m.toolbox.SetWidth(inner)
	roomH := max(msg.Height-(m.toolbox.Height()+marginV), 1)
	m.room = m.room.HandleResize(inner, roomH)
	m.room = m.room.SetDebug(m.debug)
	if m.showStartupHelpTip && m.room.Ready() && len(m.room.HistoryRecords()) == 0 {
		m.room = m.room.AppendSystem("tip: type /help for commands and shortcuts")
		m.showStartupHelpTip = false
	}
	return m
}

func (m Model) clearSubmittedComposer(raw string) room.Model {
	if m.room.ComposeValue() != raw {
		return m.room
	}
	return m.room.SetComposeValue("")
}

func (m Model) restoreSubmittedComposer(raw string) Model {
	if m.room.ComposeValue() == "" {
		m.room = m.room.SetComposeValue(raw)
	}
	return m
}

func (m *Model) releaseSubmissionGate() {
	m.submissionPending = false
	m.submissionAwaitingDispatch = ""
}

func (m Model) presentInterpreterSnapshot(snapshot interpreter.Snapshot) (Model, tea.Cmd) {
	m = m.updateParticipantColors(snapshot.Participants)
	var cmd tea.Cmd
	m.toolbox, cmd = m.toolbox.SetParticipants(snapshot.Participants)
	m = m.presentInterpreterStage(snapshot)
	if snapshot.Approval == nil {
		if m.presentedApproval.ID != 0 {
			m.presentedApproval = interpreter.Approval{}
			m.room, _ = m.room.ClearApproval()
		}
		return m, cmd
	}
	if m.presentedApproval.ID == snapshot.Approval.ID {
		return m, cmd
	}
	approval := snapshot.Approval
	m.presentedApproval = *approval
	req := *approval
	m.room = m.room.ShowApproval(req)
	return m, cmd
}

func (m Model) updateParticipantColors(participants []participant.View) Model {
	colors := make(map[participant.Alias]string, len(participants))
	for _, view := range participants {
		colors[view.Alias] = view.Color
	}
	if maps.Equal(m.colors, colors) {
		return m
	}
	// Keep the map captured by the history color resolver alive.
	clear(m.colors)
	maps.Copy(m.colors, colors)
	m.room = m.room.RefreshColors()
	return m
}

const helpKeysText = `General keys:
  Ctrl+O               toggle focus (compose ⇄ history)
  PgUp / PgDn          scroll transcript (compose/history focus)

Compose focus (separator label: compose):
  Enter                submit
  Ctrl+C               clear composer
  Ctrl+V               paste system clipboard
  Ctrl+G               open $EDITOR for multi-line compose
  Ctrl+X               (when staged) interrupt + send
  Esc                  (when staged) edit staged message

History focus (separator label: history):
  Arrow keys           move text cursor (view follows cursor)
  Home / End           move to start / end of current line
  Shift+arrows         select text
  Ctrl+Shift+← / →     select by word
  Esc                  clear selection; otherwise return to compose
  Ctrl+G               open transcript in $EDITOR (read-only)
  Ctrl+C               copy selected text (no selection: no action)

Approval prompt (separator label: approval):
  ↑/↓ or j/k           change selection
  PgUp / PgDn          scroll request details
  Enter                confirm selection
  Esc / Ctrl+C         send Cancel if offered; otherwise Decline

UI hints:
  The separator label shows the current focus: compose/history/approval
  In history focus, move the cursor and use Shift+arrows to select text`

func (m Model) renderHelp(help interpreter.HelpListed) Model {
	var text strings.Builder
	text.WriteString("[help]\n\nCommands:\n")
	writeHelpEntries(&text, help.Commands)
	writeHelpEntries(&text, m.applicationHelpEntries())
	text.WriteString("\n")
	text.WriteString(helpKeysText)
	m.room = m.room.AppendSystem(text.String())
	return m
}

func writeHelpEntries(text *strings.Builder, entries []interpreter.HelpEntry) {
	for _, entry := range entries {
		if len(entry.Usage) > 20 {
			fmt.Fprintf(text, "  %s\n  %-20s %s\n", entry.Usage, "", entry.Description)
			continue
		}
		fmt.Fprintf(text, "  %-20s %s\n", entry.Usage, entry.Description)
	}
}

func (m Model) applicationHelpEntries() []interpreter.HelpEntry {
	var entries []interpreter.HelpEntry
	for _, command := range m.observer.ApplicationCommands() {
		if command.Name != "quit" && !m.debug {
			continue
		}
		entries = append(entries, interpreter.HelpEntry{Usage: "/" + command.Name, Description: command.Description})
	}
	return entries
}

func (m Model) debugView() Model {
	if !m.room.Ready() {
		m.room = m.room.AppendSystem("[debug] not ready")
		return m
	}
	m.room = m.room.AppendSystem("[debug]\n" + m.room.HistoryDebugSummary())
	return m
}

// shutdownApplication keeps blocking cleanup off the UI and publication loops.
func (m Model) shutdownApplication() tea.Cmd {
	return func() tea.Msg {
		m.interpreter.Close()
		// Queue behind drained submission outcomes before allowing the UI to exit.
		_ = m.observer.dispatch(shutdownCompleted{})
		return nil
	}
}
