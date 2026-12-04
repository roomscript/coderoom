package ui

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/roomscript/coderoom/internal/agent"
	"github.com/roomscript/coderoom/internal/interpreter"
	"github.com/roomscript/coderoom/internal/participant"
	"github.com/roomscript/coderoom/internal/session"
)

// This fixed-state session keeps a broadcast pending without external agents.
type initialStateSession struct{ observer session.Observer }

func (*initialStateSession) Execute(session.Command) (session.ExecutionID, error) { return 1, nil }
func (s *initialStateSession) AddObserver(observer session.Observer) session.ParticipantSnapshot {
	s.observer = observer
	return session.ParticipantSnapshot{}
}
func (*initialStateSession) CreateParticipantSendPlan(participant.Alias) session.ParticipantSendPlan {
	return session.ParticipantSendPlan{}
}
func (*initialStateSession) Participants() []participant.View {
	return []participant.View{{Alias: testAlias("ada"), Status: participant.StatusWorking, StartupReady: true, Color: "#123456"}}
}
func (s *initialStateSession) Participant(alias participant.Alias) (participant.View, bool) {
	return s.Participants()[0], alias == testAlias("ada")
}
func (s *initialStateSession) ParticipantByName(name string) (participant.View, bool) {
	return s.Participants()[0], name == "ada"
}
func (*initialStateSession) Shutdown() {}

func (s *initialStateSession) SubscribeParticipants(func(session.Event)) (session.ParticipantSnapshot, func()) {
	return session.ParticipantSnapshot{Participants: s.Participants()}, func() {}
}

func TestNew_consumesEventsQueuedBeforeUIConstruction(t *testing.T) {
	sess := &initialStateSession{}
	observer := NewObserver()
	t.Cleanup(observer.Close)
	interp, err := interpreter.NewWithApplicationCommands(context.Background(), sess, ".", observer.ApplicationCommands(), interpreter.WithObserver(observer))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(interp.Close)
	sess.observer.OnEvent(session.AgentReady{Alias: testAlias("ada")})
	sess.observer.OnEvent(session.AgentMessage{Alias: testAlias("ada"), Msg: agent.Message{StreamID: "output", Mode: agent.ModeStream, Content: agent.Output{Text: "existing output"}}})
	sess.observer.OnEvent(session.ApprovalRequested{ID: 7, Alias: testAlias("ada"), Req: agent.ApprovalRequest{Presentation: agent.ApprovalPresentation{Summary: "approve existing work?"}, Options: []agent.ApprovalOption{agent.OptionAccept, agent.OptionDecline}}})
	if err := interp.Submit("next turn"); err != nil {
		t.Fatal(err)
	}
	initial := interp.Snapshot()
	if initial.Stage == nil || initial.Approval == nil || len(initial.Room.Records) == 0 {
		t.Fatalf("fixture state = %#v", initial)
	}

	m := New(interp, observer, ".")
	t.Cleanup(m.Close)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(Model)
	m = consumeQueuedStartup(t, m)
	requireInitialPresentation(t, m, initial)

	sess.observer.OnEvent(session.AgentMessage{Alias: testAlias("ada"), Msg: agent.Message{StreamID: "output", Mode: agent.ModeStream, Content: agent.Output{Text: " continued"}}})
	requireSubsequentStreamUpdate(t, m, interp.Snapshot())
}

func consumeQueuedStartup(t *testing.T, m Model) Model {
	t.Helper()
	// Startup and application events have been queued since interpreter construction.
	completed := false
	for !completed || !m.interpreterStagePresented {
		event, ok := m.observer.queue.PullTimeout(2 * time.Second)
		if !ok {
			t.Fatal("timed out consuming queued startup events")
		}
		m, _ = m.handleInterpreterEvent(event.(interpreterEventMsg).event)
		if _, succeeded := event.(interpreterEventMsg).event.(interpreter.SubmissionSucceeded); succeeded {
			completed = true
		}
	}
	return m
}

func requireInitialPresentation(t *testing.T, m Model, initial interpreter.Snapshot) {
	t.Helper()
	if !reflect.DeepEqual(m.room.HistoryRecords(), initial.Room.Records) {
		t.Fatalf("initial records = %#v, want %#v", m.room.HistoryRecords(), initial.Room.Records)
	}
	if !m.room.IsStreaming(testAlias("ada")) {
		t.Fatal("existing stream was not initialized")
	}
	if m.colors[testAlias("ada")] != "#123456" {
		t.Fatal("existing participant color was not initialized")
	}
	if m.presentedApproval.ID != 7 || !strings.Contains(m.room.View(), "approve existing work?") {
		t.Fatal("existing approval was not initialized")
	}
	if !m.interpreterStagePresented || m.room.ComposeValue() != initial.Stage.Raw {
		t.Fatal("existing stage was not initialized behind approval")
	}
	if event, ok := m.observer.queue.PullTimeout(20 * time.Millisecond); ok {
		t.Fatalf("unexpected duplicate queued event: %T", event)
	}

}

func requireSubsequentStreamUpdate(t *testing.T, m Model, expected interpreter.Snapshot) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for !reflect.DeepEqual(m.room.HistoryRecords(), expected.Room.Records) && time.Now().Before(deadline) {
		event, ok := m.observer.queue.PullTimeout(time.Until(deadline))
		if !ok {
			t.Fatal("timed out waiting for subsequent stream update")
		}
		m, _ = m.handleInterpreterEvent(event.(interpreterEventMsg).event)
	}
	if !reflect.DeepEqual(m.room.HistoryRecords(), expected.Room.Records) {
		t.Fatal("subsequent update duplicated or lost records")
	}
}
