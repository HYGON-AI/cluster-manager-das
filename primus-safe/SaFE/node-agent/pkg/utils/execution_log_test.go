package utils

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestExecutionLogRotationAndRedaction(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "execution-errors.jsonl")
	if err := os.WriteFile(path, []byte("legacy\n"), 0600); err != nil {
		t.Fatal(err)
	}
	logger, err := NewExecutionLogger(path, 160, 2)
	if err != nil {
		t.Fatal(err)
	}
	assertMode(t, dir, 0755)
	assertMode(t, path, 0644)
	record := ExecutionErrorRecord{Time: time.Now(), Node: "n1", MonitorID: "001", Script: "check.sh", ExitCode: 2, FailureReason: "failed"}
	for i := 0; i < 4; i++ {
		if err := logger.Write(record); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("rotation missing: %v", err)
	}
	assertMode(t, path+".1", 0644)
	if _, err := os.Stat(path + ".5"); !os.IsNotExist(err) {
		t.Fatalf("rotation kept more than five total files")
	}
	args := RedactArguments([]string{"visible", "token=abc", "hidden"}, []string{"public", "public", "sensitive"})
	if args[0] != "visible" || args[1] != "[REDACTED]" || args[2] != "[REDACTED]" {
		t.Fatalf("unexpected redaction: %#v", args)
	}
	all := RedactArguments([]string{"literal"}, nil)
	if !strings.Contains(all[0], "REDACTED") {
		t.Fatalf("missing sensitivity metadata exposed literal: %#v", all)
	}
}

func TestRedactTextUsesUTF8SafeIdempotentLimit(t *testing.T) {
	input := strings.Repeat("\u4e2d", 1366)
	got := RedactText(input)
	if !utf8.ValidString(got) {
		t.Fatal("redacted text limit split a UTF-8 rune")
	}
	if len(got) > redactedTextMaxBytes+len(TruncatedSuffix) {
		t.Fatalf("redacted text exceeded its bound: %d", len(got))
	}
	if repeated := RedactText(got); repeated != got {
		t.Fatalf("redacted text limit is not idempotent: got=%q repeated=%q", got, repeated)
	}
}

func TestExecutionScriptDisplayPreservesAuditIdentity(t *testing.T) {
	raw := "/checks/gpu_hsl_link_010.sh"
	record := ExecutionErrorRecord{MonitorID: "010", Script: raw}
	for _, platform := range []string{"hcu", "legacy"} {
		t.Setenv("PRIMUS_SAFE_PLATFORM", platform)
		got := ExecutionScriptDisplay(record)
		if platform == "hcu" && got != "HSL link check (monitor 010)" {
			t.Fatalf("unexpected label: %s", got)
		}
		if platform == "legacy" && got != filepath.Base(raw) {
			t.Fatalf("legacy label changed: %s", got)
		}
		if record.Script != raw {
			t.Fatal("raw script identity changed")
		}
	}
}
