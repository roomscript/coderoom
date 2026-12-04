package room

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/roomscript/coderoom/internal/interpreter"
	roomstate "github.com/roomscript/coderoom/internal/room"
	"github.com/roomscript/coderoom/internal/ui/room/approval"
)

func flattenCmd(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, sub := range batch {
			out = append(out, flattenCmd(sub)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func firstDecisionMsg(t *testing.T, msgs []tea.Msg) ApprovalDecisionMsg {
	t.Helper()
	for _, msg := range msgs {
		if decision, ok := msg.(ApprovalDecisionMsg); ok {
			return decision
		}
	}
	t.Fatalf("expected ApprovalDecisionMsg in %#v", msgs)
	return ApprovalDecisionMsg{}
}

func TestApprovalMode_enterEmitsApprovalDecisionMsgAndReturnsToCompose(t *testing.T) {
	m := newTestModel(t)
	m = m.HandleResize(80, 20)
	m = m.ShowApproval(interpreter.Approval{
		Summary: "approve?",
		Options: []interpreter.ApprovalOption{{ID: "decline"}, {ID: "accept"}},
	})

	next, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown})) // select accept
	if cmd != nil {
		t.Fatal("expected no cmd from navigation")
	}

	// Enter produces a ConfirmMsg, which must be fed back into Update to get a decision.
	next, cmd = next.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if cmd == nil {
		t.Fatal("expected cmd from approval confirm")
	}
	confirm := cmd()
	if _, ok := confirm.(approval.ConfirmMsg); !ok {
		t.Fatalf("expected ConfirmMsg, got %T", confirm)
	}

	next2, cmd2 := next.Update(confirm)
	if cmd2 == nil {
		t.Fatal("expected cmd producing ApprovalDecisionMsg after confirm")
	}
	decision := firstDecisionMsg(t, flattenCmd(cmd2))
	if decision.Choice.OptionID != "accept" {
		t.Fatalf("choice = %q, want accept", decision.Choice.OptionID)
	}
	if next2.input.kind != inputCompose || next2.input.approval.Active() || next2.activeFocus != focusInput {
		t.Fatal("approval confirmation did not restore compose mode and focus")
	}
	next2, _ = next2.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
	if next2.ComposeValue() != "x" {
		t.Fatal("restored composer did not accept typing")
	}
}

func TestApprovalMode_escEmitsDeclineDecisionMsg(t *testing.T) {
	m := newTestModel(t)
	m = m.HandleResize(80, 20)
	m = m.ShowApproval(interpreter.Approval{
		Summary: "approve?",
		Options: []interpreter.ApprovalOption{{ID: "decline"}, {ID: "accept"}},
	})

	next, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEsc}))
	if cmd == nil {
		t.Fatal("expected cmd from Esc cancel")
	}
	cancel := cmd()
	if _, ok := cancel.(approval.CancelMsg); !ok {
		t.Fatalf("expected CancelMsg, got %T", cancel)
	}

	next2, cmd2 := next.Update(cancel)
	if cmd2 == nil {
		t.Fatal("expected cmd producing ApprovalDecisionMsg after cancel")
	}
	decision := firstDecisionMsg(t, flattenCmd(cmd2))
	if decision.Choice.OptionID != "decline" {
		t.Fatalf("choice = %q, want decline", decision.Choice.OptionID)
	}
	if next2.input.kind != inputCompose || next2.input.approval.Active() || next2.activeFocus != focusInput {
		t.Fatal("approval cancellation did not restore compose mode and focus")
	}
	next2, _ = next2.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
	if next2.ComposeValue() != "x" {
		t.Fatal("restored composer did not accept typing")
	}
}

func TestApprovalMode_ctrlCEmitsCancelDecisionMsg(t *testing.T) {
	m := newTestModel(t)
	m = m.HandleResize(80, 20)
	m = m.ShowApproval(interpreter.Approval{
		Summary: "approve?",
		Options: []interpreter.ApprovalOption{{ID: "accept"}, {ID: "cancel"}, {ID: "decline"}},
	})

	next, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
	if cmd == nil {
		t.Fatal("expected cmd from Ctrl+C cancel")
	}

	msgs := flattenCmd(cmd)
	decision := firstDecisionMsg(t, msgs)
	if decision.Choice.OptionID != "cancel" {
		t.Fatalf("choice = %q, want %q", decision.Choice.OptionID, "cancel")
	}
	if next.ComposeValue() != "" {
		t.Fatalf("expected return to compose mode, got %q", next.ComposeValue())
	}
}

func TestApprovalMode_ctrlCRestoresStagedComposer(t *testing.T) {
	m := newTestModel(t)
	m = m.HandleResize(80, 20)
	m = m.SetComposerStaged("next turn", "Participants busy: ada.")
	m = m.ShowApproval(interpreter.Approval{
		Summary: "approve?",
		Options: []interpreter.ApprovalOption{{ID: "accept"}, {ID: "cancel"}, {ID: "decline"}},
	})

	next, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
	if cmd == nil {
		t.Fatal("expected cmd from Ctrl+C cancel")
	}

	decision := firstDecisionMsg(t, flattenCmd(cmd))
	if decision.Choice.OptionID != "cancel" {
		t.Fatalf("choice = %q, want %q", decision.Choice.OptionID, "cancel")
	}
	if !next.IsComposerStaged() {
		t.Fatal("expected staged composer to be restored after approval cancel")
	}
	if got := next.ComposeValue(); got != "next turn" {
		t.Fatalf("restored staged text = %q, want next turn", got)
	}
	if view := next.View(); !strings.Contains(view, "Participants busy: ada.") {
		t.Fatalf("restored stage status missing: %s", view)
	}
	// Settlement can arrive after the room already hid the prompt on submission.
	next, _ = next.ClearApproval()
	if !next.IsComposerStaged() || next.ComposeValue() != "next turn" {
		t.Fatal("settlement after submission lost staged composer")
	}
}

func TestApprovalMode_cancelRestoresHistorySelectionState(t *testing.T) {
	m := prepareHistorySelectionForApproval(t)
	beforeRow, beforeCol := m.HistoryCursorPosition()
	beforeText := requireHistorySelectedText(t, m)

	m = showApprovalAndRequireInputFocus(t, m, interpreter.Approval{
		Summary: "approve?",
		Options: []interpreter.ApprovalOption{{ID: "decline"}, {ID: "accept"}},
	})

	next := cancelApproval(t, m)
	assertHistoryFocusAndSelection(t, next)
	assertHistoryCursorPosition(t, next, beforeRow, beforeCol)
	assertHistorySelectedText(t, next, beforeText)
}

func prepareHistorySelectionForApproval(t *testing.T) Model {
	t.Helper()

	m := newTestModel(t)
	m = m.HandleResize(20, 12)
	m = m.AppendSystem("hello world")
	m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: 'o', Mod: tea.ModCtrl}))
	m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyLeft, Mod: tea.ModShift}))
	m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyLeft, Mod: tea.ModShift}))
	return m
}

func requireHistorySelectedText(t *testing.T, m Model) string {
	t.Helper()

	selected, ok := m.HistorySelectedText()
	if !ok {
		t.Fatal("expected active history selection before approval")
	}
	return selected
}

func showApprovalAndRequireInputFocus(t *testing.T, m Model, req interpreter.Approval) Model {
	t.Helper()

	m = m.ShowApproval(req)
	if m.activeFocus != focusInput {
		t.Fatalf("expected approval to temporarily take input focus, got %v", m.activeFocus)
	}
	return m
}

func cancelApproval(t *testing.T, m Model) Model {
	t.Helper()

	next, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEsc}))
	if cmd == nil {
		t.Fatal("expected cmd from Esc cancel")
	}
	cancel := cmd()
	if _, ok := cancel.(approval.CancelMsg); !ok {
		t.Fatalf("expected CancelMsg, got %T", cancel)
	}
	next, _ = next.Update(cancel)
	return next
}

func assertHistoryFocusAndSelection(t *testing.T, m Model) {
	t.Helper()

	if m.activeFocus != focusHistory {
		t.Fatalf("expected history focus to be restored after approval, got %v", m.activeFocus)
	}
	if !m.HistoryHasSelection() {
		t.Fatal("expected history selection to remain active after approval")
	}
}

func assertHistoryCursorPosition(t *testing.T, m Model, wantRow, wantCol int) {
	t.Helper()

	afterRow, afterCol := m.HistoryCursorPosition()
	if afterRow != wantRow || afterCol != wantCol {
		t.Fatalf("expected approval cancel to preserve history cursor; before=(%d,%d) after=(%d,%d)", wantRow, wantCol, afterRow, afterCol)
	}
}

func assertHistorySelectedText(t *testing.T, m Model, want string) {
	t.Helper()

	afterText, ok := m.HistorySelectedText()
	if !ok || afterText != want {
		t.Fatalf("expected approval cancel to preserve selected text; before=%q after=%q active=%v", want, afterText, ok)
	}
}

func TestApprovalMode_longRequestFitsFrame(t *testing.T) {
	for _, size := range []struct{ width, height int }{{80, 20}, {30, 12}, {12, 8}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := newTestModel(t).HandleResize(size.width, size.height)
			m = m.ShowApproval(interpreter.Approval{
				Summary: "[→ eve] approve command execution: python3 -I -c '\nprint(\"Monday\")\nprint(\"Tuesday\")\nprint(\"Wednesday\")\nprint(\"Thursday\")\nprint(\"Friday\")\n' (Run a five-line Python script that prints the work days)",
				Options: []interpreter.ApprovalOption{{ID: "accept"}, {ID: "decline"}, {ID: "cancel"}},
			})
			for i := 0; i < 3; i++ {
				view := ansi.Strip(m.View())
				if rows := strings.Count(view, "\n") + 1; rows > size.height {
					t.Fatalf("frame has %d rows, budget %d:\n%s", rows, size.height, view)
				}
				for _, line := range strings.Split(view, "\n") {
					if ansi.StringWidth(line) > size.width {
						t.Fatalf("line exceeds width %d: %q", size.width, line)
					}
				}
				choice, _ := m.input.approval.SelectedOption()
				label := []string{"Approve", "Decline", "Decline and stop turn"}[i]
				// The smallest frame shows only the first wrapped label row.
				label = strings.Split(ansi.Wrap(label, size.width-2, ""), "\n")[0]
				if !strings.Contains(view, "> "+label) {
					t.Fatalf("selected option %q not visible:\n%s", choice.OptionID, view)
				}
				m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
			}
		})
	}
}

func TestApprovalMode_pagingScrollsRequestInsteadOfHistory(t *testing.T) {
	m := newTestModel(t).HandleResize(40, 12)
	m = m.AppendSystem(strings.Repeat("history\n", 30))
	m = m.ShowApproval(interpreter.Approval{
		Summary: strings.Repeat("request\n", 10) + "request tail",
		Options: []interpreter.ApprovalOption{{ID: "accept"}, {ID: "decline"}},
	})
	historyTop := m.YOffset()
	for i := 0; i < 15; i++ {
		m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
	}
	if !strings.Contains(m.View(), "request tail") || m.YOffset() != historyTop {
		t.Fatalf("paging failed to scroll the approval independently: %q", m.View())
	}
	for _, label := range []string{"> Approve", "  Decline"} {
		if !strings.Contains(m.View(), label) {
			t.Fatalf("option %q is not pinned: %q", label, m.View())
		}
	}
}

func TestFileApprovalPagingScrollsHistory(t *testing.T) {
	m := newTestModel(t).HandleResize(80, 24)
	m = m.AppendSystem(strings.Repeat("evidence\n", 80))
	m = m.ShowApproval(interpreter.Approval{Kind: interpreter.ApprovalFileChange, Paths: []string{"file"}, Options: []interpreter.ApprovalOption{{ID: "accept"}, {ID: "decline"}}})
	top := m.YOffset()
	m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}))
	if m.YOffset() >= top || m.activeFocus != focusInput || m.input.approval.Selected() != 0 || !m.input.approval.Active() {
		t.Fatal("file approval paging did not scroll history with approval focus")
	}
	m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
	if m.YOffset() != top {
		t.Fatal("Page Down did not restore history position")
	}
	m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: 'o', Mod: tea.ModCtrl}))
	if m.activeFocus != focusHistory || !m.input.approval.Active() {
		t.Fatal("Ctrl+O lost approval")
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'g', Mod: tea.ModCtrl}))
	if cmd == nil {
		t.Fatal("history Ctrl+G did not request transcript inspection")
	}
}

func TestFileApprovalRestoresStagedComposer(t *testing.T) {
	m := newTestModel(t).HandleResize(80, 24)
	m = m.SetComposerStaged("next turn", "Participants busy: ada.")
	m = m.ShowApproval(interpreter.Approval{Kind: interpreter.ApprovalFileChange, Paths: []string{"file"}, Options: []interpreter.ApprovalOption{{ID: "accept"}}})
	m, _ = m.ClearApproval()
	if !m.IsComposerStaged() || m.ComposeValue() != "next turn" || !strings.Contains(m.View(), "Participants busy: ada.") {
		t.Fatal("file approval lost staged composer")
	}
}

func TestFileApprovalEditorRetainsFullEvidence(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("EDITOR", "true")
	m := newTestModel(t).HandleResize(80, 24)
	m = m.SetComposerStaged("next turn", "Participants busy: ada.")
	text := "⚡ Approval: File changes\n" + strings.Repeat("+evidence\n", 100) + "tail evidence"
	r := roomstate.Record{Kind: roomstate.KindApproval, Text: text, Decision: "Waiting for you", FileApproval: &roomstate.FileApproval{Summary: "File changes", Files: []roomstate.ApprovalFile{{Path: "file", Text: text}}}}
	m = m.ApplyTranscript(roomstate.Delta{Version: 1, RecordUpdates: []roomstate.IndexedRecord{{Index: 0, Record: r}}})
	m = m.ShowApproval(interpreter.Approval{Kind: interpreter.ApprovalFileChange, Paths: []string{"file"}, Options: []interpreter.ApprovalOption{{ID: "accept"}}})
	m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: 'o', Mod: tea.ModCtrl}))
	m, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'g', Mod: tea.ModCtrl}))
	if cmd == nil || !m.input.approval.Active() || m.ComposeValue() != "next turn" {
		t.Fatal("inspection lost pending approval or staged text")
	}
	assertFullFileTranscript(t, dir)
	m, _ = m.ClearApproval()
	assertCommandComposerRestored(t, m)
}

func assertFullFileTranscript(t *testing.T, dir string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "coderoom-transcript-*.txt"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("transcript files: %v, %v", paths, err)
	}
	content, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o400 || !strings.Contains(string(content), "tail evidence") || strings.Count(string(content), "+evidence") != 100 || !strings.Contains(string(content), "Decision: Waiting for you") {
		t.Fatal("editor did not receive complete read-only transcript")
	}
}

func TestCommandApprovalHistoryAndComposer(t *testing.T) {
	for _, kind := range []interpreter.ApprovalKind{interpreter.ApprovalCommandExecution, interpreter.ApprovalPermissions} {
		t.Run(string(kind), func(t *testing.T) { assertCompactApprovalHistoryAndComposer(t, kind) })
	}
}

func assertCompactApprovalHistoryAndComposer(t *testing.T, kind interpreter.ApprovalKind) {
	t.Helper()
	m := newTestModel(t).HandleResize(80, 24)
	m = m.AppendSystem(strings.Repeat("command evidence\n", 80))
	m = m.SetComposerStaged("next turn", "Participants busy: ada.")
	m = m.ShowApproval(interpreter.Approval{Kind: kind, Summary: "requested action", Options: []interpreter.ApprovalOption{{ID: "accept"}, {ID: "decline"}}})
	top := m.YOffset()
	m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}))
	if m.YOffset() >= top || m.activeFocus != focusInput || !m.input.approval.Active() {
		t.Fatal("command paging lost approval or history")
	}
	m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
	if m.YOffset() != top {
		t.Fatal("history position not restored")
	}
	m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	if m.input.approval.Selected() != 1 {
		t.Fatal("option navigation lost")
	}
	m, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: 'o', Mod: tea.ModCtrl}))
	if m.activeFocus != focusHistory {
		t.Fatal("history focus lost")
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'g', Mod: tea.ModCtrl}))
	if cmd == nil {
		t.Fatal("transcript inspection lost")
	}
	m, _ = m.ClearApproval()
	assertCommandComposerRestored(t, m)
}

func assertCommandComposerRestored(t *testing.T, m Model) {
	t.Helper()
	if !m.IsComposerStaged() || m.ComposeValue() != "next turn" || !strings.Contains(m.View(), "Participants busy: ada.") {
		t.Fatal("composer not restored")
	}
}

func TestApprovalModeIgnoresDelayedInputAfterPromotion(t *testing.T) {
	for _, key := range []tea.Key{{Code: tea.KeyEnter}, {Code: tea.KeyEsc}} {
		t.Run(key.String(), func(t *testing.T) {
			m := newTestModel(t).HandleResize(80, 20)
			req := interpreter.Approval{ID: 7, Options: []interpreter.ApprovalOption{{ID: "accept"}, {ID: "decline"}}}
			m = m.ShowApproval(req)
			m, cmd := m.Update(tea.KeyPressMsg(key))
			delayed := cmd()
			req.ID = 8
			m = m.ShowApproval(req)
			m, cmd = m.Update(delayed)
			if cmd != nil || !m.input.approval.Active() || m.input.approval.ID() != 8 {
				t.Fatal("A's delayed input affected B")
			}
		})
	}
}
