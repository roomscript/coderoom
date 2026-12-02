//go:build integration

package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestIntegShConfiguration uses only initialize/config/read: no login or model
// turn. Run with CODEX_VERSION_OVERRIDE set to the repository's CODEX_VERSION.
func TestIntegShConfiguration(t *testing.T) {
	if os.Getenv("CODEROOM_SH_CONFIG_INTEGRATION") != "1" {
		t.Skip("set CODEROOM_SH_CONFIG_INTEGRATION=1")
	}
	requireShellConfigPin(t)
	home := t.TempDir()
	config := `allow_login_shell = true
[shell_environment_policy.set]
BASH_ENV = "synthetic-base-bash"
ENV = "synthetic-base-env"
CODEROOM_SH_SENTINEL = "synthetic-preserved"
`
	if err := os.WriteFile(home+"/config.toml", []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	in, out := startShellConfigPeer(ctx, t, home)
	var init struct {
		UserAgent string `json:"userAgent"`
	}
	shellConfigRPC(t, in, out, 1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "coderoom-sh-config", "version": "1"}}, &init)
	t.Logf("backend=%s", init.UserAgent)
	var result struct {
		Config struct {
			AllowLoginShell  *bool `json:"allow_login_shell"`
			ShellEnvironment struct {
				Set map[string]string `json:"set"`
			} `json:"shell_environment_policy"`
		} `json:"config"`
	}
	shellConfigRPC(t, in, out, 2, "config/read", map[string]bool{"includeLayers": false}, &result)
	if result.Config.AllowLoginShell == nil || *result.Config.AllowLoginShell {
		t.Fatal("merged config must explicitly disable login shells")
	}
	for key, want := range map[string]string{"BASH_ENV": "", "ENV": "", "CODEROOM_SH_SENTINEL": "synthetic-preserved"} {
		got, present := result.Config.ShellEnvironment.Set[key]
		if !present || got != want {
			t.Fatalf("merged config: synthetic key %s missing or unexpected", key)
		}
	}
}

func requireShellConfigPin(t *testing.T) {
	t.Helper()
	pin, err := os.ReadFile("../../../CODEX_VERSION")
	if err != nil {
		t.Fatal(err)
	}
	version := os.Getenv("CODEX_VERSION_OVERRIDE")
	if version == "" || !strings.HasSuffix("\n"+strings.TrimSpace(string(pin)), "\n"+version) {
		t.Fatal("set CODEX_VERSION_OVERRIDE to the repository pin")
	}
}

func startShellConfigPeer(ctx context.Context, t *testing.T, home string) (io.Writer, *bufio.Reader) {
	t.Helper()
	args := codexArgs(AskDefault, SandboxDefault, ReasoningDefault, ReasoningSummaryDefault)
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = home
	for _, entry := range childEnv(os.Environ()) {
		if !strings.HasPrefix(entry, "CODEX_HOME=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "CODEX_HOME="+home)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return fmt.Errorf("stop config peer: %w", err)
		}
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = io.Discard // Never dump arbitrary configuration or account diagnostics.
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = out.Close(); _ = cmd.Cancel(); _ = cmd.Wait() })
	return in, bufio.NewReader(out)
}

func shellConfigRPC(t *testing.T, in io.Writer, out *bufio.Reader, id int, method string, params, result any) {
	t.Helper()
	if err := json.NewEncoder(in).Encode(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		t.Fatal(err)
	}
	for {
		line, err := out.ReadBytes('\n')
		if err != nil {
			t.Fatalf("%s: protocol read failed", method)
		}
		var msg struct {
			ID     *int
			Result json.RawMessage
			Error  json.RawMessage
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			t.Fatal("invalid app-server response")
		}
		if msg.ID == nil {
			continue
		}
		if *msg.ID != id || (len(msg.Error) > 0 && string(msg.Error) != "null") {
			t.Fatalf("%s rejected (raw configuration omitted)", method)
		}
		if err := json.Unmarshal(msg.Result, result); err != nil {
			t.Fatal("unexpected response shape")
		}
		return
	}
}
