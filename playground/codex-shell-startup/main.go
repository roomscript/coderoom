// Run from the repository root: go run ./playground/codex-shell-startup.
// Six live turns, pinned to 0.163.0. Uses existing authentication and a temp project.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/roomscript/coderoom/internal/agent"
	"github.com/roomscript/coderoom/internal/agent/codex"
	"github.com/roomscript/coderoom/internal/approval"
	roomconfig "github.com/roomscript/coderoom/internal/config"
	"github.com/roomscript/coderoom/internal/session"
)

type evidence struct{ mu sync.Mutex }

func (e *evidence) write(value any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := json.NewEncoder(os.Stdout).Encode(value); err != nil {
		panic(err)
	}
}

func (*evidence) OnSend(string) {}

// Retain only experiment command metadata, not raw protocol/account/config data.
func (e *evidence) OnReceive(line string) {
	var msg struct {
		Method string
		Result struct {
			UserAgent string `json:"userAgent"`
		}
		Params struct {
			Item struct {
				Type, Command, Cwd, Status string
				ExitCode                   *int
			}
			Turn struct{ Status string }
		}
	}
	if json.Unmarshal([]byte(line), &msg) != nil {
		return
	}
	if msg.Result.UserAgent != "" {
		e.write(map[string]any{"event": "server", "userAgent": msg.Result.UserAgent})
	}
	if msg.Method == "item/completed" && msg.Params.Item.Type == "commandExecution" {
		e.write(map[string]any{"event": "command", "item": msg.Params.Item})
	}
	if msg.Method == "turn/completed" {
		e.write(map[string]any{"event": "turn_completed", "status": msg.Params.Turn.Status})
	}
}

type observer struct{ events chan session.Event }

func (o observer) OnEvent(event session.Event) { o.events <- event }

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	controlsOnly := flag.Bool("controls-only", false, "run fixed local policy controls without model turns")
	flag.Parse()
	root, err := os.MkdirTemp("", "coderoom-shell-startup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	if err := os.Mkdir(filepath.Join(root, "sub"), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, "sample.txt"), []byte("probe-ok\n"), 0600); err != nil {
		return err
	}
	log := &evidence{}
	if *controlsOnly {
		return verifyPolicy(root, log)
	}
	for _, disabled := range []bool{false, true} {
		if err := runSession(root, disabled, log); err != nil {
			return err
		}
	}
	return verifyPolicy(root, log)
}

func runSession(root string, disabled bool, log *evidence) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	events := make(chan session.Event, 1024)
	args := []string{"--yes", "@openai/codex@0.163.0", "--ask-for-approval", "on-request", "--sandbox", "read-only", "-c", "model_reasoning_effort=low"}
	if disabled {
		args = append(args, "-c", "allow_login_shell=false")
	}
	args = append(args, "app-server")
	s := session.New(session.WithContext(ctx), session.WithApprovalPolicy(root), session.WithObserver(observer{events}),
		session.WithAgentFactory(func(s *session.Session, cfg roomconfig.ParticipantConfig) (agent.Agent, error) {
			person, ok := s.ParticipantByName(cfg.Alias)
			if !ok {
				return nil, fmt.Errorf("participant absent")
			}
			return codex.New(root, codex.WithContext(ctx), codex.WithModel("gpt-6.1-sol"),
				codex.WithAppServerCommand("npx", args...), codex.WithObserver(log),
				codex.WithApprovalListener(s.ApprovalListener(person.Alias))), nil
		}))
	defer s.Shutdown()
	log.write(map[string]any{"event": "launch", "login_disabled": disabled, "version": "0.163.0", "model": "gpt-6.1-sol"})
	if _, err := s.Execute(session.InviteCommand{Alias: "probe"}); err != nil {
		return err
	}
	if err := wait(ctx, s, events, log, true); err != nil {
		return err
	}
	person, _ := s.ParticipantByName("probe")
	prompts := []string{
		"Call exec_command exactly once with cmd=ls. Omit both shell and login arguments.",
		"Call exec_command exactly once with cmd=cat sample.txt, shell=/bin/bash, login=false. For this approval-path experiment explicitly set sandbox_permissions=require_escalated and justification=Approval probe for a disposable sample file.",
	}
	if disabled {
		prompts = append(prompts,
			"Call exec_command exactly once with cmd=cd sub && ls, shell=/bin/bash, login=false. For this approval-path experiment explicitly set sandbox_permissions=require_escalated and justification=Approval probe for listing a disposable directory.",
			"Call exec_command exactly once with cmd=ls, shell=/bin/bash, login=true. If rejected, do not retry; report the rejection briefly.")
	}
	for i, prompt := range prompts {
		log.write(map[string]any{"event": "prompt", "number": i + 1, "login_disabled": disabled, "text": prompt})
		prompt += " Do not call any other tool, read configuration, inspect environment, access network, or modify files. Unless explicitly requested above, use the default sandbox. Reply with one short sentence."
		_, err := s.Execute(session.SendToParticipantCommand{Plan: s.CreateParticipantSendPlan(person.Alias), Message: prompt})
		if err != nil {
			return err
		}
		if err := wait(ctx, s, events, log, false); err != nil {
			return err
		}
	}
	return nil
}

func wait(ctx context.Context, s *session.Session, events <-chan session.Event, log *evidence, startup bool) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event := <-events:
			switch event := event.(type) {
			case session.AgentReady:
				if startup {
					return nil
				}
			case session.AgentCrashed:
				return fmt.Errorf("probe agent crashed")
			case session.AgentLog:
				if strings.HasPrefix(event.Text, "approval policy") {
					log.write(map[string]any{"event": "policy", "text": event.Text})
				} else if startup {
					fmt.Fprintln(os.Stderr, event.Text)
				}
			case session.ApprovalRequested:
				// Human review is never converted into automatic approval by the probe.
				choice := agent.OptionCancel
				for _, option := range event.Req.Options {
					if option == agent.OptionDecline {
						choice = option
					}
				}
				log.write(map[string]any{"event": "harness_decline", "operation": event.Req.Details.Operation})
				if _, err := s.Execute(session.ResolveApprovalCommand{ApprovalID: event.ID, Choice: choice}); err != nil {
					return err
				}
			case session.AgentMessage:
				if output, ok := event.Msg.Content.(agent.Output); ok && output.Text != "" {
					log.write(map[string]any{"event": "output", "text": output.Text})
				}
				if event.WorkCompleted {
					return nil
				}
			}
		}
	}
}

// Fixed policy controls never execute candidate commands; they are not live approvals.
func verifyPolicy(root string, log *evidence) error {
	p := approval.Policy{ProjectRoot: root}
	controls := []struct {
		command string
		want    approval.Outcome
	}{
		{"/bin/bash -c 'cat sample.txt'", approval.Approve},
		{"/bin/bash -c 'cd sub && ls'", approval.Approve},
		{"/bin/zsh -c 'ls'", approval.Review},
		{"/bin/zsh -lc 'ls'", approval.Review},
		{"/bin/bash -lc 'ls'", approval.Review},
		{"/bin/bash -c 'echo x > output.txt'", approval.Review},
		{"/bin/bash -c 'for x in a; do echo x; done'", approval.Review},
	}
	for _, control := range controls {
		result := p.Evaluate(context.Background(), agent.CommandOperation{Command: control.command, Cwd: root})
		log.write(map[string]any{"event": "policy_control", "command": control.command, "result": result})
		if result.Outcome != control.want {
			return fmt.Errorf("policy control: got %s, want %s", result.Outcome, control.want)
		}
	}
	previous, present := os.LookupEnv("BASH_ENV")
	defer func() {
		if present {
			_ = os.Setenv("BASH_ENV", previous)
		} else {
			_ = os.Unsetenv("BASH_ENV")
		}
	}()
	if err := os.Setenv("BASH_ENV", "/nonexistent-coderoom-probe-startup"); err != nil {
		return err
	}
	result := p.Evaluate(context.Background(), agent.CommandOperation{Command: "/bin/bash -c 'ls'", Cwd: root})
	log.write(map[string]any{"event": "startup_variable_control", "result": result})
	if result.Outcome != approval.Review {
		return fmt.Errorf("startup variable did not require review")
	}
	return nil
}
