package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/roomscript/coderoom/internal/agent"
	"github.com/roomscript/coderoom/internal/interpreter"
	"github.com/roomscript/coderoom/internal/session"
	uiroom "github.com/roomscript/coderoom/internal/ui/room"
	"github.com/roomscript/coderoom/internal/ui/room/history/record"
)

func TestApprovalDecision_UsesInterpreterAndRendersFailure(t *testing.T) {
	m := makeReadyModel(t)
	m.presentedApproval.ID = 7

	next, _ := m.handleApprovalDecision(uiroom.ApprovalDecisionMsg{ID: 7, Choice: interpreter.ApprovalChoice{OptionID: "accept"}})
	m = next.(Model)
	if m.presentedApproval.ID != 7 {
		t.Fatalf("active approval id = %d, want 7 until settlement", m.presentedApproval.ID)
	}
	event, ok := m.observer.queue.PullTimeout(2 * time.Second)
	if !ok {
		t.Fatal("timed out waiting for approval resolution failure")
	}
	failed, ok := event.(interpreterEventMsg).event.(interpreter.OperationFailed)
	if !ok {
		t.Fatalf("event = %T, want OperationFailed", event)
	}
	m, _ = m.handleInterpreterEvent(failed)
	if !hasRecord(m, record.KindSystem, "error: resolve approval") {
		t.Fatalf("approval failure was not rendered: %v", m.room.HistoryRecords())
	}
}

func TestApprovalDecision_ShutdownFailureKeepsActiveApproval(t *testing.T) {
	m := makeReadyModel(t)
	m.presentedApproval.ID = 7
	m.interpreter.Close()

	next, _ := m.handleApprovalDecision(uiroom.ApprovalDecisionMsg{ID: 7, Choice: interpreter.ApprovalChoice{OptionID: "accept"}})
	m = next.(Model)
	if m.presentedApproval.ID != 7 {
		t.Fatalf("active approval id = %d, want 7", m.presentedApproval.ID)
	}
	if !hasRecord(m, record.KindSystem, "error: resolve approval") {
		t.Fatalf("shutdown failure was not rendered: %v", m.room.HistoryRecords())
	}
}

func TestOperationFailed_RendersInterpreterError(t *testing.T) {
	m := makeReadyModel(t)

	m, _ = m.handleInterpreterEvent(interpreter.OperationFailed{
		Operation: "resolve approval",
		Err:       errors.New("failed"),
	})

	if !hasRecord(m, record.KindSystem, "error: resolve approval") {
		t.Fatalf("operation failure was not rendered: %v", m.room.HistoryRecords())
	}
}

func TestApprovalEvents_ClearActivePrompt(t *testing.T) {
	m := makeReadyModel(t)
	m = pushEvent(m, session.ApprovalRequested{
		Alias: testAlias("ada"),
		ID:    7,
		Req: agent.ApprovalRequest{
			Presentation: agent.ApprovalPresentation{Summary: "approve?"},
			Options:      []agent.ApprovalOption{agent.OptionAccept, agent.OptionDecline},
		},
	})

	if !strings.Contains(m.room.View(), "approve?") {
		t.Fatalf("expected approval prompt in room view, got:\n%s", m.room.View())
	}

	m = pushEvent(m, session.ApprovalCleared{ID: 7})

	if strings.Contains(m.room.View(), "> Approve") {
		t.Fatalf("expected approval choices to disappear, got:\n%s", m.room.View())
	}
	if m.presentedApproval.ID != 0 {
		t.Fatalf("active approval id = %d, want 0", m.presentedApproval.ID)
	}
}

func TestApprovalEvents_IgnoreClearForDifferentApproval(t *testing.T) {
	m := makeReadyModel(t)
	m = pushEvent(m, session.ApprovalRequested{
		Alias: testAlias("ada"),
		ID:    7,
		Req: agent.ApprovalRequest{
			Presentation: agent.ApprovalPresentation{Summary: "approve?"},
			Options:      []agent.ApprovalOption{agent.OptionAccept, agent.OptionDecline},
		},
	})

	m = pushEvent(m, session.ApprovalCleared{ID: 8})

	if !strings.Contains(m.room.View(), "approve?") {
		t.Fatalf("expected mismatched clear event to preserve the visible prompt, got:\n%s", m.room.View())
	}
	if m.presentedApproval.ID != 7 {
		t.Fatalf("active approval id = %d, want 7", m.presentedApproval.ID)
	}
}

func TestApprovalEvents_ClearRestoresStagedComposer(t *testing.T) {
	m := makeReadyModel(t)
	m.room = m.room.SetComposerStaged("next turn", "Participants busy: ada.")

	if !m.room.IsComposerStaged() {
		t.Fatal("expected staged composer before approval prompt")
	}

	m = pushEvent(m, session.ApprovalRequested{
		Alias: testAlias("ada"),
		ID:    7,
		Req: agent.ApprovalRequest{
			Presentation: agent.ApprovalPresentation{Summary: "approve?"},
			Options:      []agent.ApprovalOption{agent.OptionAccept, agent.OptionDecline},
		},
	})
	m = pushEvent(m, session.ApprovalCleared{ID: 7})

	if !m.room.IsComposerStaged() {
		t.Fatal("expected staged composer to be restored after approval clear")
	}
	if got := m.room.ComposeValue(); got != "next turn" {
		t.Fatalf("restored staged text = %q, want next turn", got)
	}
	if view := m.room.View(); !strings.Contains(view, "Participants busy: ada.") {
		t.Fatalf("restored stage status missing: %s", view)
	}
	if strings.Contains(m.room.View(), "> Approve") {
		t.Fatalf("expected approval choices to disappear, got:\n%s", m.room.View())
	}
}
