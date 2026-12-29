package utils

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRotatingWriterBoundsProcessLogAndRetention(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")
	if err := os.MkdirAll(filepath.Join(dir, "fsm"), 0700); err != nil {
		t.Fatal(err)
	}
	privateState := filepath.Join(dir, "fsm", "124.json")
	if err := os.WriteFile(privateState, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "node-agent.log")
	if err := os.WriteFile(path, []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".1", []byte("legacy rotation"), 0600); err != nil {
		t.Fatal(err)
	}
	unsupportedRotation := path + ".9"
	if err := os.WriteFile(unsupportedRotation, []byte("outside keep whitelist"), 0600); err != nil {
		t.Fatal(err)
	}
	writer, err := NewRotatingWriter(path, 32, 3)
	if err != nil {
		t.Fatal(err)
	}
	assertMode(t, dir, 0755)
	assertMode(t, path, 0644)
	assertMode(t, path+".1", 0644)
	assertMode(t, unsupportedRotation, 0600)
	assertMode(t, filepath.Join(dir, "fsm"), 0700)
	assertMode(t, privateState, 0600)
	line := bytes.Repeat([]byte("x"), 20)
	for index := 0; index < 8; index++ {
		if _, err := writer.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{path, path + ".1", path + ".2"} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatalf("expected retained process log %s: %v", name, err)
		}
		if info.Size() > 32 {
			t.Fatalf("process log %s exceeded bound: %d", name, info.Size())
		}
		if info.Mode().Perm() != 0644 {
			t.Fatalf("process log %s mode = %04o, want 0644", name, info.Mode().Perm())
		}
	}
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Fatalf("process log retained more than three total files: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("after close")); err == nil {
		t.Fatal("closed process log writer accepted data")
	}
}

func TestRotatingWriterRejectsLogSymlinks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("do not follow"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "node-agent.log")
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := NewRotatingWriter(path, 32, 3); err == nil {
		t.Fatal("rotating writer accepted a symlink current log")
	}
	assertMode(t, target, 0600)

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path+".1"); err != nil {
		t.Fatal(err)
	}
	if _, err := NewRotatingWriter(path, 32, 3); err == nil {
		t.Fatal("rotating writer accepted a symlink rotated log")
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %04o, want %04o", path, got, want)
	}
}
