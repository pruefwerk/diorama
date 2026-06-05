package configpath

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCleanRelativeContentRef(t *testing.T) {
	tests := []struct {
		name      string
		ref       string
		want      string
		wantValid bool
	}{
		{name: "simple", ref: "payloads/readings.hex", want: "payloads/readings.hex", wantValid: true},
		{name: "trims whitespace", ref: "  payloads/readings.hex  ", want: "payloads/readings.hex", wantValid: true},
		{name: "cleans internal dot", ref: "payloads/./readings.hex", want: "payloads/readings.hex", wantValid: true},
		{name: "empty", ref: "", wantValid: false},
		{name: "absolute", ref: filepath.Join(string(filepath.Separator), "tmp", "readings.hex"), wantValid: false},
		{name: "parent", ref: "../readings.hex", wantValid: false},
		{name: "escaped parent", ref: "payloads/../../readings.hex", wantValid: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := CleanRelativeContentRef(tt.ref)
			if ok != tt.wantValid {
				t.Fatalf("valid = %v, want %v", ok, tt.wantValid)
			}
			if got != tt.want {
				t.Fatalf("clean ref = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveContentRefStaysWithinRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "payloads"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "payloads", "readings.hex")
	if err := os.WriteFile(path, []byte("00\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ResolveContentRef(root, "payloads/readings.hex")
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("resolved path = %q, want %q", got, want)
	}
}

func TestResolveContentRefRejectsSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink behavior requires platform-specific privileges on Windows")
	}
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "readings.hex")
	if err := os.WriteFile(outsideFile, []byte("00\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "readings.hex")); err != nil {
		t.Fatal(err)
	}

	_, err := ResolveContentRef(root, "readings.hex")
	if !errors.Is(err, ErrContentRefOutsideRoot) {
		t.Fatalf("ResolveContentRef() = %v, want %v", err, ErrContentRefOutsideRoot)
	}
}
