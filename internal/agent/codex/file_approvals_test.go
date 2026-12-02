package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/roomscript/coderoom/internal/agent"
	"github.com/roomscript/coderoom/internal/approval"
	"github.com/roomscript/coderoom/internal/room"
	"github.com/roomscript/coderoom/internal/session"
)

func fileEnvelope(method, thread, turn, item string) rpcEnvelope {
	return fileEnvelopeWithPath(method, thread, turn, item, item+"\nfile")
}

func fileEnvelopeWithPath(method, thread, turn, item, path string) rpcEnvelope {
	raw, _ := json.Marshal(map[string]any{
		"threadId": thread, "turnId": turn, "itemId": item,
		"item": map[string]any{"type": "fileChange", "id": item, "changes": []any{
			map[string]any{"path": path, "diff": "@@\n-old\n+new\n", "kind": map[string]string{"type": "update"}},
		}},
	})
	id := 7
	return rpcEnvelope{Method: method, Params: raw, ID: &id}
}

func queuedFileApproval(t *testing.T, c *Client, msg rpcEnvelope) agent.ApprovalRequest {
	t.Helper()
	if !enqueueApprovalRequest(context.Background(), c, msg) {
		t.Fatal("approval not queued")
	}
	return (<-c.approvals.bufInbox).req
}

func TestFileApprovalIdentityAndCleanup(t *testing.T) {
	for _, absolute := range []bool{false, true} {
		t.Run(fmt.Sprintf("absolute=%v", absolute), func(t *testing.T) {
			testFileApprovalIdentityAndCleanup(t, absolute)
		})
	}
}

func testFileApprovalIdentityAndCleanup(t *testing.T, absolute bool) {
	t.Helper()
	root := t.TempDir()
	pathFor := func(item string) string {
		path := item + "\nfile"
		if absolute {
			return filepath.Join(root, path)
		}
		return path
	}
	for _, cleanup := range []string{"none", methodItemCompleted, methodTurnCompleted, methodTurnFailed} {
		t.Run(cleanup, func(t *testing.T) {
			c := New(t.TempDir())
			c.initApprovals()
			for _, item := range []string{"a", "b"} {
				c.trackFileApprovalEvidence(fileEnvelopeWithPath(methodItemStarted, "thread", "turn", item, pathFor(item)))
			}
			if cleanup != "none" {
				c.trackFileApprovalEvidence(fileEnvelope(cleanup, "thread", "turn", "a"))
			}
			for _, tt := range []struct {
				thread, turn, item string
				want               bool
			}{
				{"thread", "turn", "a", cleanup == "none"},
				{"thread", "turn", "b", cleanup == "none" || cleanup == methodItemCompleted},
				{"other", "turn", "b", false}, {"thread", "other", "b", false}, {"thread", "turn", "missing", false}, {"", "turn", "b", false},
			} {
				msg := fileEnvelope(methodFileChangeRequestApproval, tt.thread, tt.turn, tt.item)
				req := queuedFileApproval(t, c, msg)
				assertFileApprovalEvidence(t, req, msg, pathFor(tt.item), tt.want, absolute && tt.want)
			}
		})
	}
}

func assertFileApprovalEvidence(t *testing.T, req agent.ApprovalRequest, msg rpcEnvelope, path string, want, known bool) {
	t.Helper()
	operation := req.Details.Operation.(agent.FileOperation)
	changes := operation.ProposedChanges
	if (len(changes) > 0) != want {
		t.Fatalf("%s: changes = %+v, want evidence %v", msg.Params, changes, want)
	}
	if want {
		expected := []agent.FileChange{{Path: path, Diff: "@@\n-old\n+new\n", ChangeKind: "update"}}
		if !reflect.DeepEqual(changes, expected) {
			t.Fatalf("wrong evidence: %+v", changes)
		}
	}
	var paths []string
	if known {
		paths = []string{path}
	}
	if operation.AllTargetsKnown != known || !reflect.DeepEqual(operation.Paths, paths) || !bytes.Equal(req.Details.Raw, msg.Params) {
		t.Fatalf("operation = %+v, want targets %v, known %v with unchanged raw evidence", operation, paths, known)
	}
}

func TestRecordedFileApprovalEvidence(t *testing.T) {
	f, err := os.Open("testdata/transcripts/0.163.0/approvals-file-change/output.transcript")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	c := New(t.TempDir())
	c.initApprovals()
	c.read.bufMessages = make(chan readMessage, 32)
	found := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var line struct {
			Message rpcEnvelope `json:"message"`
		}
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			continue
		}
		msg := line.Message
		applyRecordedFileEnvelope(t, c, msg)
		if msg.Method != methodFileChangeRequestApproval {
			continue
		}
		req := (<-c.approvals.bufInbox).req
		changes := req.Details.Operation.(agent.FileOperation).ProposedChanges
		if len(changes) != 1 || changes[0].Diff != "ok\n" || changes[0].ChangeKind != "add" {
			t.Fatalf("recorded evidence = %+v", changes)
		}
		assertRecordedAdditionPresentation(t, req)
		found = true
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("no recorded approval")
	}
}

func TestFileApprovalTargets(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	relative := "relative"
	for _, tt := range []struct {
		name, kind, path string
		move, grant      *string
		want             []string
	}{
		{"add", "add", source, nil, nil, []string{source}},
		{"delete", "delete", source, nil, nil, []string{source}},
		{"update", "update", source, nil, nil, []string{source}},
		{"move", "update", source, &destination, nil, []string{source, destination}},
		{"unknown", "rename", source, nil, nil, nil},
		{"missing kind", "", source, nil, nil, nil},
		{"relative", "add", "source", nil, nil, nil},
		{"empty", "add", "", nil, nil, nil},
		{"nul", "add", source + "\x00", nil, nil, nil},
		{"add move", "add", source, &destination, nil, nil},
		{"delete move", "delete", source, &destination, nil, nil},
		{"empty move", "update", source, new(string), nil, nil},
		{"relative move", "update", source, &relative, nil, nil},
		{"grant", "add", source, nil, &root, nil},
		{"empty grant", "add", source, nil, new(string), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := New(root)
			c.initApprovals()
			identity := fileApprovalIdentity{"thread", "turn", "item"}
			c.approvals.files = map[fileApprovalIdentity][]fileUpdateChange{identity: {
				{Path: tt.path, Kind: fileUpdateChangeKind{Type: tt.kind, MovePath: tt.move}},
			}}
			msg := fileEnvelope(methodFileChangeRequestApproval, "thread", "turn", "item")
			msg.Params, _ = json.Marshal(struct {
				fileApprovalIdentity
				GrantRoot *string `json:"grantRoot"`
			}{identity, tt.grant})
			req := queuedFileApproval(t, c, msg)
			op := req.Details.Operation.(agent.FileOperation)
			if !reflect.DeepEqual(op.Paths, tt.want) || op.AllTargetsKnown != (tt.want != nil) || !bytes.Equal(req.Details.Raw, msg.Params) {
				t.Fatalf("operation = %+v, want %v", op, tt.want)
			}
			c.approvals.files[identity][0].Path = "changed"
			c.trackFileApprovalEvidence(fileEnvelope(methodTurnCompleted, "thread", "turn", "item"))
			if op.ProposedChanges[0].Path != tt.path || !reflect.DeepEqual(op.Paths, tt.want) {
				t.Fatal("admitted snapshot changed")
			}
		})
	}
}

func TestFileApprovalMovePolicy(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	for _, tt := range []struct {
		name, destination, reason string
	}{
		{"contained", filepath.Join(root, "destination"), "file.project_contained"},
		{"protected", filepath.Join(root, "AGENTS.md"), "file.protected"},
		{"ignored", filepath.Join(root, "ignored"), "file.ignored_or_unknown"},
		{"outside", filepath.Join(t.TempDir(), "outside"), "file.path_unvalidated"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			paths, known := fileApprovalTargets([]fileUpdateChange{{Path: source, Kind: fileUpdateChangeKind{Type: "update", MovePath: &tt.destination}}})
			policy := approval.Policy{ProjectRoot: root, Ignored: func(_ context.Context, path string) (bool, error) {
				return filepath.Base(path) == "ignored", nil
			}}
			result := policy.Evaluate(context.Background(), agent.FileOperation{Paths: paths, AllTargetsKnown: known, Write: true, Cwd: root})
			if result.Reason != tt.reason {
				t.Fatalf("result = %+v", result)
			}
		})
	}
	for _, changes := range [][]fileUpdateChange{nil, {{Path: source, Kind: fileUpdateChangeKind{Type: "add"}}, {Path: "relative", Kind: fileUpdateChangeKind{Type: "add"}}}} {
		if paths, known := fileApprovalTargets(changes); known || paths != nil {
			t.Fatalf("partial targets accepted: %v", paths)
		}
	}
}

func TestInvalidFileApprovalEvidence(t *testing.T) {
	for _, changes := range []string{
		`null`, `[]`, `[null]`, `[{}]`,
		`[{"path":12,"kind":{"type":"add"}}]`,
		`[{"path":"/tmp/file","kind":{"type":"update","move_path":12}}]`,
		`[{"path":"/tmp/file","kind":null}]`,
	} {
		t.Run(changes, func(t *testing.T) {
			c := New(t.TempDir())
			c.initApprovals()
			c.trackFileApprovalEvidence(rpcEnvelope{Method: methodItemStarted, Params: json.RawMessage(
				`{"threadId":"thread","turnId":"turn","item":{"id":"item","type":"fileChange","changes":` + changes + `}}`,
			)})
			req := queuedFileApproval(t, c, fileEnvelope(methodFileChangeRequestApproval, "thread", "turn", "item"))
			op := req.Details.Operation.(agent.FileOperation)
			if op.AllTargetsKnown || len(op.Paths) != 0 {
				t.Fatalf("invalid evidence accepted: %+v", op)
			}
		})
	}
}

func assertRecordedAdditionPresentation(t *testing.T, req agent.ApprovalRequest) {
	t.Helper()
	op := req.Details.Operation.(agent.FileOperation)
	if !op.AllTargetsKnown || !reflect.DeepEqual(op.Paths, []string{op.ProposedChanges[0].Path}) {
		t.Fatalf("recorded targets = %+v", op)
	}
	r := room.New()
	t.Cleanup(r.Close)
	r.ApplyEvent(session.ApprovalRequested{ID: 1, Req: req})
	files := r.Snapshot().Records[0].FileApproval.Files
	if len(files) != 1 || files[0].Format != "addition" || files[0].Text != "ok\n" {
		t.Fatalf("recorded addition presentation = %+v", files)
	}
}

func applyRecordedFileEnvelope(t *testing.T, c *Client, msg rpcEnvelope) {
	t.Helper()
	if msg.Method != methodItemStarted && msg.Method != methodFileChangeRequestApproval {
		c.trackFileApprovalEvidence(msg)
		return
	}
	if !handleStdoutEnvelope(context.Background(), c, msg) {
		t.Fatal("recorded envelope rejected")
	}
}

func TestFileApprovalChoicesUnchanged(t *testing.T) {
	for _, choice := range []agent.ApprovalOption{agent.OptionAccept, agent.OptionAcceptForSession, agent.OptionDecline, agent.OptionCancel} {
		t.Run(string(choice), func(t *testing.T) {
			var out bytes.Buffer
			c := New(t.TempDir())
			c.proc.codexIn = nopWriteCloser{&out}
			if err := writeApprovalResult(c, 7, approvalContext{kind: agent.ApprovalFileChange}, choice); err != nil {
				t.Fatal(err)
			}
			var got rpcResponse[commandDecisionResult]
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, rpcResponse[commandDecisionResult]{ID: 7, Result: commandDecisionResult{Decision: string(choice)}}) {
				t.Fatalf("response = %+v", got)
			}
		})
	}
}

func TestFileEvidenceReleasedOnReaderExit(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprint(canceled), func(t *testing.T) {
			c := newUnstartedWithIO(t, nopWriteCloser{&bytes.Buffer{}}, strings.NewReader(""), nil)
			c.trackFileApprovalEvidence(fileEnvelope(methodItemStarted, "thread", "turn", "a"))
			c.read.bufMessages = make(chan readMessage, 1)
			if canceled {
				c.lifecycle.cancelFn()
			}
			readCodexOutWorker(c.lifecycle.ctx, c)
			if len(c.approvals.files) != 0 {
				t.Fatal("reader exit retained evidence")
			}
		})
	}
}
