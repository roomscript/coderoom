package shell

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckSystemExecutable(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(dir, "tool")
	if err := os.WriteFile(outside, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"system-link":   "/bin/sh",
		"outside-link":  outside,
		"dangling-link": filepath.Join(dir, "missing"),
	} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name, path string
		wantErr    bool
	}{
		{"system shell", "/bin/sh", false},
		{"resolved system link", filepath.Join(dir, "system-link"), false},
		{"outside system", outside, true},
		{"resolved outside link", filepath.Join(dir, "outside-link"), true},
		{"missing", filepath.Join(dir, "missing"), true},
		{"dangling link", filepath.Join(dir, "dangling-link"), true},
		{"directory", "/usr/bin", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckSystemExecutable(tt.path); (err != nil) != tt.wantErr {
				t.Fatalf("CheckSystemExecutable error = %v, want error %v", err, tt.wantErr)
			}
		})
	}
}

func TestIsSystemExecutable(t *testing.T) {
	for _, tt := range []struct {
		name, path string
		mode       fs.FileMode
		want       bool
	}{
		{"bin", "/bin/tool", 0755, true},
		{"usr bin", "/usr/bin/tool", 0755, true},
		{"cargo coreutils", "/usr/lib/cargo/bin/coreutils/tool", 0755, true},
		{"nested directory", "/usr/bin/nested/tool", 0755, false},
		{"outside directory", "/tmp/tool", 0755, false},
		{"group writable", "/usr/bin/tool", 0775, false},
		{"other writable", "/usr/bin/tool", 0757, false},
		{"directory mode", "/usr/bin/tool", fs.ModeDir | 0755, false},
		{"symlink mode", "/usr/bin/tool", fs.ModeSymlink | 0755, false},
		{"executable bits checked by caller", "/usr/bin/tool", 0600, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := isSystemExecutable(tt.path, tt.mode); got != tt.want {
				t.Fatalf("isSystemExecutable = %v, want %v", got, tt.want)
			}
		})
	}
}
