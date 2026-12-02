package shell

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// CheckSystemExecutable checks that path resolves to a regular file in a supported system
// directory without group or other write permission. Callers separately check
// command lookup and executable permission bits where required. No candidate is run.
func CheckSystemExecutable(path string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return fmt.Errorf("stat executable: %w", err)
	}
	if !isSystemExecutable(resolved, info.Mode()) {
		return fmt.Errorf("executable is not a regular system file: %s", resolved)
	}
	return nil
}

func isSystemExecutable(path string, mode fs.FileMode) bool {
	dir := filepath.Dir(path)
	systemDir := dir == "/usr/bin" || dir == "/bin" || dir == "/usr/lib/cargo/bin/coreutils"
	return systemDir && mode.IsRegular() && mode.Perm()&0022 == 0
}
