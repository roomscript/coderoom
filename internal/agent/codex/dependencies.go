package codex

import (
	"context"
	"fmt"
	"os/exec"

	"github.com/roomscript/coderoom/internal/agent"
	"github.com/roomscript/coderoom/internal/agent/depcheck"
	"github.com/roomscript/coderoom/internal/shell"
)

// ExternalDependencies lists the checks for the command Start would launch.
// With WithAppServerCommand, only that command's presence is checked: an
// arbitrary app-server peer has no known way to report its version.
func (c *Client) ExternalDependencies() []agent.Dependency {
	if len(c.proc.appServerCmd) > 0 {
		return []agent.Dependency{depcheck.Installed(c.proc.appServerCmd[0])}
	}
	pkg := codexPackage()
	return []agent.Dependency{
		depcheck.Installed("npx"),
		depcheck.ReportsVersion(c.proc.cwd, "npx", pkg),
		shellDependency("/bin/sh"),
	}
}

func shellDependency(path string) agent.Dependency {
	return agent.Dependency{
		Description: path + " is a system executable",
		Verify: func(context.Context) error {
			if _, err := exec.LookPath(path); err != nil {
				return fmt.Errorf("look up shell: %w", err)
			}
			if err := shell.CheckSystemExecutable(path); err != nil {
				return fmt.Errorf("check shell metadata: %w", err)
			}
			return nil
		},
	}
}
