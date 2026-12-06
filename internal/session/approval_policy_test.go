package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/roomscript/coderoom/internal/agent"
	"github.com/roomscript/coderoom/internal/approval"
	"github.com/roomscript/coderoom/internal/participant"
)

type approvalAuditObserver func(Event)

func (f approvalAuditObserver) OnEvent(e Event) { f(e) }

func TestProjectOperationPreservesInput(t *testing.T) {
	for _, tt := range []struct {
		name            string
		operation, want agent.Operation
	}{
		{"file default cwd", agent.FileOperation{Paths: []string{"/project/file"}, AllTargetsKnown: true}, agent.FileOperation{Cwd: "/project", Paths: []string{"/project/file"}, AllTargetsKnown: true}},
		{"file explicit cwd", agent.FileOperation{Cwd: "/explicit", Paths: []string{"file"}}, agent.FileOperation{Cwd: "/explicit", Paths: []string{"file"}}},
		{"command unknown cwd", agent.CommandOperation{Command: "ls"}, agent.CommandOperation{Command: "ls"}},
		{"partial HTTP", agent.HTTPOperation{Method: "GET"}, agent.HTTPOperation{Method: "GET"}},
		{"absent", nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before, err := json.Marshal(tt.operation)
			if err != nil {
				t.Fatal(err)
			}
			if got := projectOperation(tt.operation, "/project"); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("operation = %+v; want %+v", got, tt.want)
			}
			after, err := json.Marshal(tt.operation)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatal("caller operation mutated")
			}
		})
	}
}

func TestApprovalPolicyIndependentOfRole(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "read.md")
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"builder", "reviewer", "architect", "documenter", "tester", ""} {
		t.Run(role, func(t *testing.T) {
			var s *Session
			s = New(WithApprovalPolicy(root), WithObserver(approvalAuditObserver(func(event Event) {
				switch event := event.(type) {
				case AgentLog:
					if strings.Contains(event.Text, "PRIVATE") {
						t.Error("secret in policy audit")
					}
				case ApprovalRequested:
					s.approvals.resolve(event.ID, agent.OptionDecline)
				}
			})))
			defer s.Shutdown()
			person := participant.New("ada", role, participant.InitiativeManual)
			if err := s.addParticipant(person); err != nil {
				t.Fatal(err)
			}
			s.approvalPolicy.Ignored = func(_ context.Context, path string) (bool, error) { return filepath.Base(path) == "ignored.md", nil }
			for _, tt := range []struct {
				name, path string
				write      bool
				want       agent.ApprovalOption
			}{
				{"read", file, false, agent.OptionAccept},
				{"write", filepath.Join(root, "new.md"), true, agent.OptionAccept},
				{"protected", filepath.Join(root, "AGENTS.md"), true, agent.OptionDecline},
				{"ignored", filepath.Join(root, "ignored.md"), true, agent.OptionDecline},
				{"outside", outside, true, agent.OptionDecline},
			} {
				t.Run(tt.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(context.Background(), time.Second)
					defer cancel()
					req := agent.ApprovalRequest{Options: []agent.ApprovalOption{agent.OptionAccept, agent.OptionDecline}, Details: agent.ApprovalDetails{RequestID: "PRIVATE", Raw: json.RawMessage(`{"content":"PRIVATE"}`), Operation: agent.FileOperation{Paths: []string{tt.path}, Write: tt.write, AllTargetsKnown: true}}}
					got, err := s.ApprovalListener(person.Alias).Decide(ctx, req)
					if err != nil || got.Choice != tt.want {
						t.Fatalf("got %+v, %v; want %s", got, err, tt.want)
					}
				})
			}
		})
	}
}

func TestFilePolicyManualQueueBoundary(t *testing.T) {
	for _, known := range []bool{true, false} {
		t.Run(fmt.Sprint(known), func(t *testing.T) {
			root := t.TempDir()
			manual := false
			var s *Session
			s = New(WithApprovalPolicy(root), WithObserver(approvalAuditObserver(func(event Event) {
				if request, ok := event.(ApprovalRequested); ok {
					manual = true
					s.approvals.resolve(request.ID, agent.OptionDecline)
				}
			})))
			defer s.Shutdown()
			s.approvalPolicy.Ignored = func(context.Context, string) (bool, error) { return false, nil }
			person := participant.New("ada", "builder", participant.InitiativeManual)
			if err := s.addParticipant(person); err != nil {
				t.Fatal(err)
			}
			req := agent.ApprovalRequest{
				Options: []agent.ApprovalOption{agent.OptionAccept, agent.OptionAcceptForSession, agent.OptionDecline},
				Details: agent.ApprovalDetails{Operation: agent.FileOperation{
					Paths: []string{filepath.Join(root, "new.md")}, Write: true, AllTargetsKnown: known,
				}},
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			got, err := s.ApprovalListener(person.Alias).Decide(ctx, req)
			want := agent.OptionDecline
			if known {
				want = agent.OptionAccept
			}
			if err != nil || got.Choice != want || manual == known {
				t.Fatalf("decision=%+v err=%v manual=%v", got, err, manual)
			}
		})
	}
}

func TestApprovalPolicyCancellationDuringAudit(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "read.md")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := New(WithApprovalPolicy(root), WithObserver(approvalAuditObserver(func(Event) { cancel() })))
	defer s.Shutdown()
	req := agent.ApprovalRequest{Options: []agent.ApprovalOption{agent.OptionAccept}, Details: agent.ApprovalDetails{Operation: agent.FileOperation{Paths: []string{path}, AllTargetsKnown: true}}}
	decision, err := s.decideApproval(ctx, participant.Alias{}, req, nil)
	if err == nil || decision.Choice != "" {
		t.Fatal("canceled evaluation returned a stale grant")
	}
}

func TestApprovalPolicyShutdownStopsFileCheck(t *testing.T) {
	root := t.TempDir()
	s := New(WithApprovalPolicy(root))
	defer s.Shutdown()
	started := make(chan struct{})
	s.approvalPolicy.Ignored = func(ctx context.Context, _ string) (bool, error) {
		close(started)
		<-ctx.Done()
		return false, ctx.Err()
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.decideApproval(context.Background(), participant.Alias{}, agent.ApprovalRequest{Details: agent.ApprovalDetails{Operation: agent.FileOperation{Paths: []string{filepath.Join(root, "new.md")}, Write: true, AllTargetsKnown: true}}}, nil)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("file check did not start")
	}
	s.Shutdown()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("shutdown returned a grant")
		}
	case <-time.After(time.Second):
		t.Fatal("file check did not stop")
	}
}

func TestPolicyApprovalChoice(t *testing.T) {
	for _, tt := range []struct {
		outcome   approval.Outcome
		choice    agent.ApprovalOption
		automatic bool
	}{
		{approval.Approve, agent.OptionAccept, true},
		{approval.Decline, agent.OptionDecline, true},
		{approval.Review, "", false},
		{"", "", false},
	} {
		t.Run(string(tt.outcome), func(t *testing.T) {
			choice, automatic := policyApprovalChoice(tt.outcome)
			if choice != tt.choice || automatic != tt.automatic {
				t.Fatalf("response = %q, %v", choice, automatic)
			}
		})
	}
}

func TestDefaultApprovalPolicyShell(t *testing.T) {
	root := t.TempDir()
	isolateGitTestEnvironment(t)
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, ".config"))
	t.Setenv("PATH", "/usr/bin:/bin")
	if err := os.Mkdir(filepath.Join(root, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "design.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	s := New(WithApprovalPolicy(root))
	defer s.Shutdown()
	alias := registerIdleBeforeReadyParticipant(t, s)
	for _, command := range []string{"ls -la docs", "cat docs/design.md | head -n 20", "git status --short; git diff --stat; echo done", "cd docs && ls && head -n 20 design.md", "/bin/sh -c 'git status --short && git diff --stat'", "echo '$(rm -rf .)'"} {
		t.Run(command, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			req := agent.ApprovalRequest{Options: []agent.ApprovalOption{agent.OptionAccept}, Details: agent.ApprovalDetails{Operation: agent.CommandOperation{Command: command, Cwd: root}}}
			got, err := s.ApprovalListener(alias).Decide(ctx, req)
			if err != nil || got.Choice != agent.OptionAccept {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

type waitingGETScanner struct{ started chan struct{} }

type cleanGETScanner struct{ calls int }

func (*cleanGETScanner) Discover() bool { return true }
func (s *cleanGETScanner) Scan(context.Context, []byte) approval.Result {
	s.calls++
	return approval.Result{Outcome: approval.Approve, Reason: "get.scan_clean"}
}

func TestApprovalPolicyRedirectCleanBypassesHumanReview(t *testing.T) {
	manualRequests := 0
	s := New(WithApprovalPolicy(t.TempDir()), WithObserver(approvalAuditObserver(func(event Event) {
		if _, ok := event.(ApprovalRequested); ok {
			manualRequests++
		}
	})))
	defer s.Shutdown()
	scanner := &cleanGETScanner{}
	s.approvalPolicy.Scanner = scanner
	alias := registerIdleBeforeReadyParticipant(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := s.ApprovalListener(alias).Decide(ctx, getReviewRequest(true))
	if err != nil || got.Choice != agent.OptionAccept || manualRequests != 0 || scanner.calls != 1 {
		t.Fatalf("decision=%+v err=%v manual=%d scans=%d", got, err, manualRequests, scanner.calls)
	}
}

type findingGETScanner struct{ calls int }

func (*findingGETScanner) Discover() bool { return true }
func (s *findingGETScanner) Scan(context.Context, []byte) approval.Result {
	s.calls++
	return approval.Result{Outcome: approval.Review, Reason: "get.secret_detected", FindingCount: 2, FindingRules: [8]string{"github-pat"}}
}

func TestApprovalPolicyGETRequiresHumanReview(t *testing.T) {
	for _, choice := range []agent.ApprovalOption{agent.OptionAccept, agent.OptionDecline} {
		for _, tt := range []struct {
			name, reason string
			redirects    bool
			scanCalls    int
		}{
			{"WebFetch redirect finding", "get.secret_detected", true, 1},
			{"scanner finding", "get.secret_detected", false, 1},
		} {
			t.Run(tt.name, func(t *testing.T) {
				manualRequests := 0
				var logs []string
				var s *Session
				s = New(WithApprovalPolicy(t.TempDir()), WithObserver(approvalAuditObserver(func(event Event) {
					switch event := event.(type) {
					case ApprovalRequested:
						manualRequests++
						assertGETReviewWarning(t, event.Req)
						s.approvals.resolve(event.ID, choice)
					case AgentLog:
						logs = append(logs, event.Text)
					}
				})))
				defer s.Shutdown()
				scanner := &findingGETScanner{}
				s.approvalPolicy.Scanner = scanner
				person := participant.New("sun", "", participant.InitiativeManual)
				if err := s.addParticipant(person); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				got, err := s.ApprovalListener(person.Alias).Decide(ctx, getReviewRequest(tt.redirects))
				if err != nil {
					t.Fatal(err)
				}
				if got.Choice != choice {
					t.Fatalf("decision=%+v err=%v manual requests=%d", got, err, manualRequests)
				}
				if manualRequests != 1 {
					t.Fatalf("manual requests=%d", manualRequests)
				}
				if scanner.calls != tt.scanCalls {
					t.Fatalf("scanner calls=%d, want %d", scanner.calls, tt.scanCalls)
				}
				assertGETReviewLogs(t, logs, tt.reason)
			})
		}
	}
}

func getReviewRequest(redirects bool) agent.ApprovalRequest {
	return agent.ApprovalRequest{
		Kind: agent.ApprovalPermissions, Options: []agent.ApprovalOption{agent.OptionAccept, agent.OptionDecline},
		Details: agent.ApprovalDetails{Backend: "claude", Tool: "WebFetch", Operation: agent.HTTPOperation{
			Method: "GET", URL: "https://documentation.finapi.io/webform", FollowsRedirects: redirects,
		}},
	}
}

func assertGETReviewLogs(t *testing.T, logs []string, reason string) {
	t.Helper()
	if len(logs) != 2 {
		t.Fatalf("policy logs=%q", logs)
	}
	if !strings.Contains(logs[0], "outcome=review reason="+reason) {
		t.Fatalf("policy logs=%q, want review reason %s", logs, reason)
	}
}

func assertGETReviewWarning(t *testing.T, req agent.ApprovalRequest) {
	t.Helper()
	if !strings.Contains(req.Presentation.Explanation, "Automatic screening") {
		t.Error("manual request lacks screening warning")
	}
	if !strings.Contains(req.Presentation.Evidence, "Scanner findings: 2") {
		t.Error("manual request lacks finding summary")
	}
}

func (*waitingGETScanner) Discover() bool { return true }
func (s *waitingGETScanner) Scan(ctx context.Context, _ []byte) approval.Result {
	close(s.started)
	<-ctx.Done()
	return approval.Result{Outcome: approval.Approve, Reason: "get.scan_clean"}
}

func TestApprovalPolicyShutdownStopsGETScan(t *testing.T) {
	s := New(WithApprovalPolicy(t.TempDir()))
	defer s.Shutdown()
	scanner := &waitingGETScanner{started: make(chan struct{})}
	s.approvalPolicy.Scanner = scanner
	done := make(chan error, 1)
	go func() {
		_, err := s.decideApproval(context.Background(), participant.Alias{}, agent.ApprovalRequest{Details: agent.ApprovalDetails{Operation: agent.HTTPOperation{Method: "GET", URL: "https://example.com"}}}, nil)
		done <- err
	}()
	select {
	case <-scanner.started:
	case <-time.After(time.Second):
		t.Fatal("scanner did not start")
	}
	s.Shutdown()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("shutdown returned a grant")
		}
	case <-time.After(time.Second):
		t.Fatal("scan not canceled")
	}
}

// Git approval fixtures must not inherit the caller's pager or Git overrides.
func isolateGitTestEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("PAGER", "cat")
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(key, "GIT_") {
			continue
		}
		// Setenv registers restoration; an empty value still counts as an override
		// to the policy, so remove the variable entirely for the fixture.
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func TestApprovalIdentityExcludesPresentation(t *testing.T) {
	req := agent.ApprovalRequest{Details: agent.ApprovalDetails{Backend: "codex", RequestID: "request", Tool: "shell", Raw: []byte(`{"reason":"backend reason"}`), Operation: agent.CommandOperation{Command: "git diff", Cwd: "/project"}}}
	before := approvalIdentity(req.Details)
	req.Presentation = agent.ApprovalPresentation{Summary: "new label", Explanation: "new reason", Evidence: "new evidence"}
	if after := approvalIdentity(req.Details); before != after {
		t.Fatal("presentation changed diagnostic identity")
	}
	for _, tt := range []struct {
		name   string
		change func(*agent.ApprovalDetails)
	}{
		{"backend", func(e *agent.ApprovalDetails) { e.Backend = "claude" }},
		{"request", func(e *agent.ApprovalDetails) { e.RequestID = "other" }},
		{"tool", func(e *agent.ApprovalDetails) { e.Tool = "other" }},
		{"raw", func(e *agent.ApprovalDetails) { e.Raw = []byte(`{"reason":"different backend reason"}`) }},
		{"operation", func(e *agent.ApprovalDetails) {
			e.Operation = agent.CommandOperation{Command: "git status", Cwd: "/project"}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			details := req.Details
			tt.change(&details)
			if approvalIdentity(details) == before {
				t.Fatal("backend identity change was ignored")
			}
		})
	}
}

func TestEnrichPolicyReviewPreservesRequest(t *testing.T) {
	req := agent.ApprovalRequest{
		Kind:         agent.ApprovalPermissions,
		Details:      agent.ApprovalDetails{Backend: "claude", RequestID: "id", Raw: json.RawMessage(`{"unknown":"value"}`), Operation: agent.HTTPOperation{Method: "GET", URL: "https://example.com"}},
		Options:      []agent.ApprovalOption{agent.OptionAccept, agent.OptionDecline},
		Presentation: agent.ApprovalPresentation{Summary: "Tool: WebFetch", Explanation: "Original explanation", Evidence: "Original evidence"},
	}
	for _, reason := range []string{"get.secret_detected", "get.validation_incomplete", "get.scanner_missing", "get.scanner_error", "get.scanner_timeout"} {
		t.Run(reason, func(t *testing.T) {
			before := req
			got := enrichPolicyReview(req, approval.Result{Outcome: approval.Review, Reason: reason, FindingCount: 2, FindingRules: [8]string{"github-pat"}})
			if !reflect.DeepEqual(req, before) {
				t.Fatal("caller changed")
			}
			original := got
			original.Presentation = req.Presentation
			if !reflect.DeepEqual(original, req) {
				t.Fatal("request identity or caller data changed")
			}
			if got.Presentation.Summary != req.Presentation.Summary || !strings.HasSuffix(got.Presentation.Explanation, req.Presentation.Explanation) || !strings.HasPrefix(got.Presentation.Evidence, req.Presentation.Evidence) {
				t.Fatal("original presentation lost")
			}
			if reason != "get.secret_detected" && strings.Contains(got.Presentation.Explanation, "possible secret") {
				t.Fatal("incomplete scan claimed a finding")
			}
		})
	}
}

type timeoutGETScanner struct{}

func (timeoutGETScanner) Discover() bool { return true }
func (timeoutGETScanner) Scan(context.Context, []byte) approval.Result {
	return approval.Result{Outcome: approval.Review, Reason: "get.scanner_timeout"}
}

func TestApprovalPolicyScannerTimeoutReviewsLiveRequest(t *testing.T) {
	var s *Session
	manual := 0
	s = New(WithApprovalPolicy(t.TempDir()), WithObserver(approvalAuditObserver(func(event Event) {
		if event, ok := event.(ApprovalRequested); ok {
			manual++
			if !strings.Contains(event.Req.Presentation.Explanation, "could not complete") {
				t.Error("timeout warning missing")
			}
			s.approvals.resolve(event.ID, agent.OptionAccept)
		}
	})))
	defer s.Shutdown()
	s.approvalPolicy.Scanner = timeoutGETScanner{}
	person := participant.New("sun", "", participant.InitiativeManual)
	if err := s.addParticipant(person); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := s.ApprovalListener(person.Alias).Decide(ctx, agent.ApprovalRequest{Options: []agent.ApprovalOption{agent.OptionAccept, agent.OptionDecline}, Details: agent.ApprovalDetails{Operation: agent.HTTPOperation{Method: "GET", URL: "https://example.com"}}})
	if err != nil || got.Choice != agent.OptionAccept || manual != 1 {
		t.Fatalf("got %+v, error %v, manual %d", got, err, manual)
	}
}

func TestApprovalPolicyRequestCancellationStopsGETScan(t *testing.T) {
	manual := 0
	s := New(WithApprovalPolicy(t.TempDir()), WithObserver(approvalAuditObserver(func(event Event) {
		if _, ok := event.(ApprovalRequested); ok {
			manual++
		}
	})))
	defer s.Shutdown()
	scanner := &waitingGETScanner{started: make(chan struct{})}
	s.approvalPolicy.Scanner = scanner
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.decideApproval(ctx, participant.Alias{}, agent.ApprovalRequest{Details: agent.ApprovalDetails{Operation: agent.HTTPOperation{Method: "GET", URL: "https://example.com"}}}, nil)
		done <- err
	}()
	select {
	case <-scanner.started:
	case <-time.After(time.Second):
		t.Fatal("scan did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil || manual != 0 {
			t.Fatal("canceled request was admitted")
		}
	case <-time.After(time.Second):
		t.Fatal("scan did not stop")
	}
}
