//go:build unix

package ccleft

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecInRunsInDir(t *testing.T) {
	dir := t.TempDir()
	out, err := execIn(dir)(context.Background(), []string{"PATH=" + os.Getenv("PATH")}, "pwd")
	if err != nil {
		t.Fatalf("pwd: %v: %s", err, out)
	}
	want, _ := filepath.EvalSymlinks(dir)
	got, _ := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	if got != want {
		t.Fatalf("ran in %q, want %q", got, want)
	}
}
