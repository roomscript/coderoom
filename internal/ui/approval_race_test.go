package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/roomscript/coderoom/internal/agent"
	"github.com/roomscript/coderoom/internal/interpreter"
	"github.com/roomscript/coderoom/internal/session"
)

type approvalSession struct {
	*session.Session
	observer   session.Observer
	resolves   chan session.ResolveApprovalCommand
	resolveErr error
}

func (s *approvalSession) AddObserver(o session.Observer) session.ParticipantSnapshot {
	s.observer = o
	return s.Session.AddObserver(o)
}

func (s *approvalSession) Execute(command session.Command) (session.ExecutionID, error) {
	if resolve, ok := command.(session.ResolveApprovalCommand); ok {
		s.resolves <- resolve
		return 1, s.resolveErr
	}
	id, err := s.Session.Execute(command)
	if err != nil {
		return id, fmt.Errorf("execute test command: %w", err)
	}
	return id, nil
}

func makeApprovalRaceModel(t *testing.T, resolveErr error) (Model, *approvalSession) {
	t.Helper()
	s := &approvalSession{Session: newTestSession(t), resolves: make(chan session.ResolveApprovalCommand, 4), resolveErr: resolveErr}
	observer := NewObserver()
	t.Cleanup(observer.Close)
	interp := interpreter.New(context.Background(), s, t.TempDir(), interpreter.WithObserver(observer))
	t.Cleanup(interp.Close)
	m := New(interp, observer, ".").handleResize(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = consumeInterpreterStateChange(t, m)
	s.observer.OnEvent(session.ApprovalRequested{ID: 7, Alias: testAlias("ada"), Req: agent.ApprovalRequest{Options: []agent.ApprovalOption{agent.OptionAccept}}})
	m = consumeInterpreterPresentation(t, m, func(m Model) bool { return m.presentedApproval.ID == 7 })
	return m, s
}

func TestApprovalSubmissionIgnoresQueuedSnapshot(t *testing.T) {
	m, s := makeApprovalRaceModel(t, nil)
	old := m.interpreter.Snapshot()
	m, cmd := m.handleKey(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	next, cmd := m.Update(cmd())
	m = next.(Model)
	for _, msg := range approvalMessages(cmd) {
		next, _ = m.Update(msg)
		m = next.(Model)
	}
	m, _ = m.presentInterpreterSnapshot(old)
	if approvalVisible(m) {
		t.Fatal("submitted A reopened from queued snapshot")
	}
	m = consumeInterpreterPresentation(t, m, func(m Model) bool { return m.presentedApproval.ID == 0 })
	if len(s.resolves) != 1 {
		t.Fatalf("resolve count = %d, want 1", len(s.resolves))
	}
	old.Approval.ID = 8
	m, _ = m.presentInterpreterSnapshot(old)
	if !approvalVisible(m) {
		t.Fatal("new B was not displayed")
	}
}

func approvalMessages(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var messages []tea.Msg
		for _, sub := range batch {
			messages = append(messages, approvalMessages(sub)...)
		}
		return messages
	}
	return []tea.Msg{msg}
}

func approvalVisible(m Model) bool {
	return strings.Contains(m.room.View(), "> Approve")
}

func TestApprovalDecisionIgnoresPromotedRequest(t *testing.T) {
	m := makeReadyModel(t)
	a := interpreter.Approval{ID: 7, Options: []interpreter.ApprovalOption{{ID: "accept"}}}
	m, _ = m.presentInterpreterSnapshot(interpreter.Snapshot{Approval: &a})
	m, cmd := m.handleKey(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	next, cmd := m.Update(cmd())
	m = next.(Model)
	messages := approvalMessages(cmd)
	b := a
	b.ID = 8
	m, _ = m.presentInterpreterSnapshot(interpreter.Snapshot{Approval: &b})
	for _, msg := range messages {
		next, _ = m.Update(msg)
		m = next.(Model)
	}
	if m.presentedApproval.ID != 8 || !approvalVisible(m) {
		t.Fatal("delayed A decision affected B")
	}
}

func TestApprovalFailureRestoresPrompt(t *testing.T) {
	for _, closed := range []bool{false, true} {
		t.Run(fmt.Sprintf("closed=%t", closed), func(t *testing.T) {
			m, _ := makeApprovalRaceModel(t, errors.New("failed"))
			a := m.presentedApproval
			m.room = m.room.SetComposerStaged("next turn", "waiting")
			m, _ = m.presentInterpreterSnapshot(interpreter.Snapshot{Approval: &a})
			if closed {
				m.interpreter.Close()
			}
			m, cmd := m.handleKey(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
			next, cmd := m.Update(cmd())
			m = next.(Model)
			if !m.room.IsComposerStaged() || m.room.ComposeValue() != "next turn" {
				t.Fatal("submission lost staged composer")
			}
			for _, msg := range approvalMessages(cmd) {
				next, _ = m.Update(msg)
				m = next.(Model)
			}
			if !closed {
				m = consumeInterpreterUntil(t, m, func(event interpreter.Event) bool { _, ok := event.(interpreter.OperationFailed); return ok })
			}
			if !approvalVisible(m) {
				t.Fatal("failed resolution stranded prompt")
			}
			if !closed && m.interpreter.Snapshot().Approval == nil {
				t.Fatal("failed resolution discarded live approval")
			}
			assertApprovalFailureIgnoresSuccessor(t, m)
		})
	}
}

func assertApprovalFailureIgnoresSuccessor(t *testing.T, m Model) {
	t.Helper()
	b := m.presentedApproval
	b.ID = 8
	m, _ = m.presentInterpreterSnapshot(interpreter.Snapshot{Approval: &b})
	m, _ = m.handleInterpreterEvent(interpreter.OperationFailed{ApprovalID: 7, Operation: "resolve approval", Err: errors.New("failed")})
	if m.presentedApproval.ID != 8 || !approvalVisible(m) {
		t.Fatal("A failure affected B")
	}
}
