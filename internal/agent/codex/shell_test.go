package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/roomscript/coderoom/internal/agent"
)

func TestChildEnv(t *testing.T) {
	for _, parent := range [][]string{nil, {"BASH_ENV=secret", "ENV=", "PATH=/bin", "BASH_ENV=again", "ENV=again", "SHELL=/bin/zsh", "OTHER=a=b"}} {
		original := append([]string(nil), parent...)
		got := childEnv(parent)
		want := []string{}
		if len(parent) > 0 {
			want = []string{"PATH=/bin", "SHELL=/bin/zsh", "OTHER=a=b"}
		}
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(parent, original) {
			t.Fatalf("filter = %v; parent changed: %v", got, !reflect.DeepEqual(parent, original))
		}
		if len(got) > 0 {
			got[0] = "changed"
			if !reflect.DeepEqual(parent, original) {
				t.Fatal("filter aliases parent")
			}
		}
	}
}

func TestShellInstructionsHandshake(t *testing.T) {
	for _, prompt := range []string{"", "participant instructions\n", "participant\n\n" + shellGuidance} {
		t.Run(prompt, func(t *testing.T) {
			c := New("/authoritative", WithSystemPrompt(prompt))
			want := composeSystemPrompt(prompt)
			if composeSystemPrompt(want) != want {
				t.Fatal("duplicate suffix")
			}
			for range 2 {
				var in bytes.Buffer
				c.proc.codexIn = nopWriteCloser{&in}
				c.proc.codexOut = bufio.NewReader(bytes.NewBufferString(line(`{"id":1,"result":{}}`) + line(`{"id":2,"result":{"thread":{"id":"th1"}}}`)))
				c.rpc.msgID = 0
				if _, err := rpcHandshake(c); err != nil {
					t.Fatal(err)
				}
				var request struct {
					Params struct {
						DeveloperInstructions string `json:"developerInstructions"`
						Cwd                   string `json:"cwd"`
					}
				}
				lines := bytes.Split(bytes.TrimSpace(in.Bytes()), []byte("\n"))
				if err := json.Unmarshal(lines[1], &request); err != nil {
					t.Fatal(err)
				}
				if request.Params.DeveloperInstructions != want || request.Params.Cwd != "/authoritative" || c.proc.systemPrompt != prompt {
					t.Fatalf("handshake = %+v, original = %q", request, c.proc.systemPrompt)
				}
			}
		})
	}
}

func TestCustomCommandShellControls(t *testing.T) {
	argv := []string{"/bin/sh", "-c", "exit 0", "", "argument with spaces"}
	c := New(t.TempDir(), WithAppServerCommand(argv[0], argv[1:]...))
	if !reflect.DeepEqual(c.proc.commandArgs(), argv) {
		t.Fatal("custom argv changed")
	}
	t.Setenv("BASH_ENV", "unused")
	t.Setenv("ENV", "unused")
	if err := c.proc.start(); err != nil {
		t.Fatal(err)
	}
	if err := c.proc.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	_ = c.proc.codexIn.Close()
	_ = c.proc.stdout.Close()
	_ = c.proc.codexErr.Close()
	for _, entry := range c.proc.cmd.Env {
		if entry == "BASH_ENV=unused" || entry == "ENV=unused" {
			t.Fatal("inherited startup variable")
		}
	}
}

func TestShellDependency(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "sh")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\n"), 0700); err != nil { //nolint:gosec // executable dependency fixture
		t.Fatal(err)
	}
	for _, tt := range []struct {
		path    string
		wantErr bool
	}{
		{"/bin/sh", false}, {filepath.Join(dir, "missing"), true}, {executable, true},
	} {
		if err := shellDependency(tt.path).Verify(context.Background()); (err != nil) != tt.wantErr {
			t.Fatalf("%s: %v", tt.path, err)
		}
	}
	resolved, err := filepath.EvalSymlinks("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("local sh implementation: %s", resolved)
}

func TestShellApprovalUsesReportedEvidence(t *testing.T) {
	for _, cwd := range []string{"", "/reported/sub"} {
		command := `/bin/sh -c 'cd sub && ls'`
		raw, err := json.Marshal(map[string]string{"command": command, "cwd": cwd})
		if err != nil {
			t.Fatal(err)
		}
		req, err := normalizeCommandApproval(raw)
		if err != nil {
			t.Fatal(err)
		}
		op := req.Details.Operation.(agent.CommandOperation)
		if op.Command != command || op.Cwd != cwd || !bytes.Equal(req.Details.Raw, raw) {
			t.Fatalf("evidence changed: %+v", op)
		}
	}
}
