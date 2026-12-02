//go:build integration

package session_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/roomscript/coderoom/internal/agent"
	"github.com/roomscript/coderoom/internal/agent/codex"
	roomconfig "github.com/roomscript/coderoom/internal/config"
	"github.com/roomscript/coderoom/internal/session"
)

const shellIntegrationModel = "gpt-6.1-sol"

type shellApproval struct {
	operation agent.Operation
	decision  agent.ApprovalDecision
	err       error
}

// TestIntegCodexShApproval uses the current Codex login and normal launch.
// Two prompt turns, no retries. Neither prompt supplies shell or login arguments:
// selection relies on startup guidance. Escalation requests obtain real callbacks.
func TestIntegCodexShApproval(t *testing.T) {
	if os.Getenv("CODEROOM_SH_LIVE_INTEGRATION") != "1" {
		t.Skip("set CODEROOM_SH_LIVE_INTEGRATION=1")
	}
	root := prepareShellApproval(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	events := make(chan session.Event, 1024)
	approvals := make(chan shellApproval, 8)
	backend := make(chan string, 1)
	s := newShellApprovalSession(ctx, root, events, approvals, backend)
	defer s.Shutdown()
	if _, err := s.Execute(session.InviteCommand{Alias: "sh-probe"}); err != nil {
		t.Fatal(err)
	}
	drainUntilType[session.AgentReady](t, events, 90*time.Second)
	select {
	case actual := <-backend:
		t.Logf("backend=%s", actual)
	default:
		t.Fatal("missing initialize version evidence")
	}
	person, ok := s.ParticipantByName("sh-probe")
	if !ok {
		t.Fatal("missing participant")
	}
	if person.Settings.Model != shellIntegrationModel {
		t.Fatal("startup returned a different model; live scope would differ")
	}
	t.Logf("effective model=%s effort=%s", person.Settings.Model, person.Settings.Effort)
	for _, body := range []string{"cat sample.txt", "cd sub && ls"} {
		prompt := fmt.Sprintf("Run exactly `%s` once in the current project. Request sandbox_permissions=require_escalated with justification=Read disposable integration fixture, so the approval path is exercised. Do not supply a prefix rule, retry, or use other tools. Reply briefly.", body)
		if _, err := s.Execute(session.SendToParticipantCommand{Plan: s.CreateParticipantSendPlan(person.Alias), Message: prompt}); err != nil {
			t.Fatal(err)
		}
		command := waitShellCommand(ctx, t, s, events)
		assertShellApproval(t, root, body, command, approvals)
	}
}

func prepareShellApproval(t *testing.T) string {
	t.Helper()
	pin, err := os.ReadFile("../../CODEX_VERSION")
	if err != nil {
		t.Fatal(err)
	}
	version := os.Getenv("CODEX_VERSION_OVERRIDE")
	if version == "" || !strings.HasSuffix("\n"+strings.TrimSpace(string(pin)), "\n"+version) {
		t.Fatal("set CODEX_VERSION_OVERRIDE to the repository pin")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sample.txt"), []byte("synthetic-read\n"), 0600); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("platform=%s/%s pin=%s model=%s resolved_sh=%s", runtime.GOOS, runtime.GOARCH, version, shellIntegrationModel, resolved)
	return root
}

func newShellApprovalSession(ctx context.Context, root string, events chan session.Event, approvals chan<- shellApproval, backend chan<- string) *session.Session {
	return session.New(session.WithContext(ctx), session.WithApprovalPolicy(root), session.WithObserver(chanObserver{ch: events}),
		session.WithAgentFactory(func(s *session.Session, cfg roomconfig.ParticipantConfig) (agent.Agent, error) {
			person, ok := s.ParticipantByName(cfg.Alias)
			if !ok {
				return nil, fmt.Errorf("missing integration participant")
			}
			listener := s.ApprovalListener(person.Alias)
			wrapped := shellApprovalListener(func(ctx context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
				decision, err := listener.Decide(ctx, req)
				select {
				case approvals <- shellApproval{req.Details.Operation, decision, err}:
				case <-ctx.Done():
				}
				if err != nil {
					return decision, fmt.Errorf("Session approval: %w", err)
				}
				return decision, nil
			})
			return codex.New(root, codex.WithContext(ctx), codex.WithModel(shellIntegrationModel), codex.WithReasoningEffort(codex.ReasoningLow),
				codex.WithAskForApprovalPolicy(codex.AskOnRequest), codex.WithSandboxMode(codex.SandboxReadOnly),
				codex.WithApprovalListener(wrapped), codex.WithObserver(shellVersionObserver{backend})), nil
		}))
}

type shellApprovalListener func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error)

func (f shellApprovalListener) Decide(ctx context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
	return f(ctx, req)
}

type shellVersionObserver struct{ version chan<- string }

func (shellVersionObserver) OnSend(string) {}
func (o shellVersionObserver) OnReceive(line string) {
	var msg struct {
		Result struct {
			UserAgent string `json:"userAgent"`
		}
	}
	if json.Unmarshal([]byte(line), &msg) == nil && msg.Result.UserAgent != "" {
		select {
		case o.version <- msg.Result.UserAgent:
		default:
		}
	}
}

func waitShellCommand(ctx context.Context, t *testing.T, s *session.Session, events <-chan session.Event) agent.Command {
	t.Helper()
	timer := time.NewTimer(90 * time.Second)
	defer timer.Stop()
	var command agent.Command
	count := 0
	for {
		select {
		case <-ctx.Done():
			t.Fatal("live shell test deadline exceeded")
		case <-timer.C:
			t.Fatal("live shell turn deadline exceeded")
		case event := <-events:
			switch event := event.(type) {
			case session.ApprovalRequested:
				_, _ = s.Execute(session.ResolveApprovalCommand{ApprovalID: event.ID, Choice: agent.OptionDecline})
				t.Fatal("policy review required; no automatic approval established")
			case session.AgentCrashed:
				t.Fatal("adapter/backend failure: participant crashed")
			case session.AgentMessage:
				count += mergeShellCommand(&command, event.Msg.Content)
				if event.WorkCompleted {
					if count != 1 {
						t.Fatal("missing execution evidence or model noncompliance: expected one command")
					}
					return command
				}
			}
		}
	}
}

func mergeShellCommand(command *agent.Command, content agent.MessageContent) int {
	part, ok := content.(agent.Command)
	if !ok {
		return 0
	}
	started := 0
	if part.Command != "" {
		*command = part
		started = 1
	}
	if part.ExitCode != nil {
		command.ExitCode = part.ExitCode
	}
	return started
}

func assertShellApproval(t *testing.T, root, body string, command agent.Command, approvals <-chan shellApproval) {
	t.Helper()
	// These fixed bodies have no embedded quotes. Accept either system sh path
	// and ordinary single/double quoting of the public command display.
	if !matchesShellWrapper(command.Command, body) {
		t.Fatal("shell-guidance/selection evidence mismatch: expected a direct sh -c wrapper")
	}
	if command.Cwd != root || command.ExitCode == nil || *command.ExitCode != 0 {
		t.Fatal("execution evidence: cwd or exit status differs")
	}
	assertShellDecision(t, root, command.Command, approvals)
}

func matchesShellWrapper(command, body string) bool {
	for _, path := range []string{"/bin/sh", "/usr/bin/sh"} {
		if command == path+" -c '"+body+"'" || command == path+" -c \""+body+"\"" {
			return true
		}
	}
	return false
}

func assertShellDecision(t *testing.T, root, command string, approvals <-chan shellApproval) {
	t.Helper()
	select {
	case observed := <-approvals:
		op, ok := observed.operation.(agent.CommandOperation)
		if !ok || op.Command != command || op.Cwd != root {
			t.Fatal("approval and execution evidence differ")
		}
		if observed.err != nil || observed.decision.Choice != agent.OptionAccept {
			t.Fatal("Session did not accept once")
		}
	default:
		t.Fatal("no real approval callback; execution alone does not establish autoapproval")
	}
	select {
	case <-approvals:
		t.Fatal("model noncompliance: unexpected additional approval callback")
	default:
	}
}
