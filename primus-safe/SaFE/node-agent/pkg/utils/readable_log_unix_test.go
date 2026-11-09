//go:build !windows

package utils

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestReadableLogsApplyExplicitModesUnderDeploymentUmask(t *testing.T) {
	oldMask := syscall.Umask(0027)
	defer syscall.Umask(oldMask)

	dir := filepath.Join(t.TempDir(), "node")
	processPath := filepath.Join(dir, "node-agent.log")
	processLog, err := NewRotatingWriter(processPath, 1024, 5)
	if err != nil {
		t.Fatal(err)
	}
	if err := processLog.Close(); err != nil {
		t.Fatal(err)
	}
	executionPath := filepath.Join(dir, "execution-errors.jsonl")
	if _, err := NewExecutionLogger(executionPath, 1024, 5); err != nil {
		t.Fatal(err)
	}

	assertMode(t, dir, 0755)
	assertMode(t, processPath, 0644)
	assertMode(t, executionPath, 0644)
}

func TestReadableLogsRejectWritableDirectoryAndHardLink(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")
	if err := os.MkdirAll(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if _, err := NewRotatingWriter(filepath.Join(dir, "node-agent.log"), 1024, 5); err == nil {
		t.Fatal("readable log accepted a group/other-writable directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, filepath.Join(dir, "node-agent.log")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	if _, err := NewRotatingWriter(filepath.Join(dir, "node-agent.log"), 1024, 5); err == nil {
		t.Fatal("readable log accepted a hard-linked current file")
	}
	assertMode(t, target, 0600)
}
